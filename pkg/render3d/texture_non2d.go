package render3d

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Texture3DMip holds packed voxel bytes for one mipmap level of a 3D volume texture.
// Voxels are ordered slice-by-slice along Z (z in [0, depth)), row-by-row along Y,
// and texel-by-texel along X.
type Texture3DMip struct {
	Data         []byte
	BytesPerRow  uint32 // 0 means tightly packed (mipWidth * bytesPerPixel)
	RowsPerImage uint32 // 0 means tightly packed (mipHeight)
}

// Texture3DDesc configures [UploadTexture3D].
type Texture3DDesc struct {
	// Label names the volume texture in GPU capture tools and [Resources].
	Label string
	// Width, Height, and Depth are the base level volume dimensions in texels; all three must be positive.
	Width  uint32
	Height uint32
	Depth  uint32
	// Format selects the uncompressed volume texture format. Zero ([gpu.FormatUndefined]) defaults to [gpu.FormatRGBA8Unorm]. Depth/stencil, compressed, and import-only formats are rejected.
	Format gpu.TextureFormat
	// MipLevels sets the number of 3D mipmap levels to allocate (down to max(1, dim>>mip)). Zero defaults to max(1, uint32(len(Mips))).
	MipLevels uint32
	// Data optionally supplies mip level 0 voxel bytes. Mutually exclusive with Mips. When both Data and Mips are empty, an empty volume texture is allocated ready for [GPUTexture3D.UpdateBox].
	Data []byte
	// BytesPerRow optionally sets the byte stride between consecutive rows in Data (0 means tightly packed Width * bytesPerPixel).
	BytesPerRow uint32
	// RowsPerImage optionally sets the row stride between consecutive Z slices in Data (0 means tightly packed Height).
	RowsPerImage uint32
	// Mips optionally supplies explicit voxel data for mip levels 0..len(Mips)-1. Mutually exclusive with Data.
	Mips []Texture3DMip
	// Usage overrides the GPU texture usage flags. Zero defaults to [gpu.TextureSampled] | [gpu.TextureCopyDst]; [gpu.TextureCopyDst] is always added when uploading initial data. [gpu.TextureStorageBinding] is rejected for 3D textures.
	Usage gpu.TextureUsage
	// Retained keeps a CPU shadow copy inside NSGo so the 3D texture and its uploaded writes are recreated automatically after a GPU device loss.
	Retained bool
}

func (d Texture3DDesc) effectiveFormat() gpu.TextureFormat {
	if d.Format == gpu.FormatUndefined {
		return gpu.FormatRGBA8Unorm
	}
	return d.Format
}

func (d Texture3DDesc) effectiveMipLevels() uint32 {
	if d.MipLevels > 0 {
		return d.MipLevels
	}
	if len(d.Mips) > 0 {
		return uint32(len(d.Mips))
	}
	return 1
}

// Validate checks dimensions, format, mip chain bounds, and byte buffer sizes for d.
// Every error wraps [ErrInvalidTexture].
func (d Texture3DDesc) Validate() error {
	if d.Width == 0 || d.Height == 0 || d.Depth == 0 {
		return fmt.Errorf("%w: 3D texture dimensions %dx%dx%d must be positive", ErrInvalidTexture, d.Width, d.Height, d.Depth)
	}
	format := d.effectiveFormat()
	bpp, err := validateUncompressedTextureFormat(format)
	if err != nil {
		return fmt.Errorf("%w: 3D texture %v", ErrInvalidTexture, err)
	}
	if d.Usage&gpu.TextureStorageBinding != 0 {
		return fmt.Errorf("%w: 3D textures do not support TextureStorageBinding usage", ErrInvalidTexture)
	}
	if len(d.Data) > 0 && len(d.Mips) > 0 {
		return fmt.Errorf("%w: cannot specify both Data and Mips for 3D texture", ErrInvalidTexture)
	}
	mipLevels := d.effectiveMipLevels()
	maxMips := gpu.MaxMipLevels3D(d.Width, d.Height, d.Depth)
	if mipLevels > maxMips {
		return fmt.Errorf("%w: 3D texture mip levels %d exceed maximum %d for %dx%dx%d", ErrInvalidTexture, mipLevels, maxMips, d.Width, d.Height, d.Depth)
	}
	if len(d.Mips) > 0 && uint64(len(d.Mips)) > uint64(mipLevels) {
		return fmt.Errorf("%w: 3D texture provides %d mip payloads exceeding MipLevels %d", ErrInvalidTexture, len(d.Mips), mipLevels)
	}
	if len(d.Data) > 0 {
		if _, _, err := validate3DBoxLayout(d.Width, d.Height, d.Depth, bpp, d.BytesPerRow, d.RowsPerImage, len(d.Data)); err != nil {
			return fmt.Errorf("mip level 0: %w", err)
		}
	}
	for lvl, m := range d.Mips {
		mw, mh, md := gpu.MipSize3D(d.Width, d.Height, d.Depth, uint32(lvl))
		if _, _, err := validate3DBoxLayout(mw, mh, md, bpp, m.BytesPerRow, m.RowsPerImage, len(m.Data)); err != nil {
			return fmt.Errorf("mip level %d: %w", lvl, err)
		}
	}
	return nil
}

// GPUTexture3D is a scope-owned 3D volume texture ([gpu.Dim3D]) on an NSGo [gpu.Device],
// sampleable from WGSL as texture_3d<f32> (for volumetric clouds, noise, SDFs, medical
// volumes, and 3D LUTs).
//
// Textures created by [UploadTexture3D] belong to an internal child of the [*core.Scope]
// passed at upload and are released when that scope is disposed or earlier via
// [GPUTexture3D.Close]. Non-owning wrappers returned by [WrapGPUTexture3D] detach on
// Close without closing the caller's underlying [*gpu.Texture]. Use it from the engine
// goroutine, like the [gpu.Device] it came from.
type GPUTexture3D struct {
	tex       *gpu.Texture
	owner     *core.Scope
	width     uint32
	height    uint32
	depth     uint32
	mipLevels uint32
	format    gpu.TextureFormat
	label     string
	trackID   uint64
	retained  bool
	nonOwning bool
	closed    bool
}

// UploadTexture3D validates desc and allocates a [gpu.Dim3D] volume texture on dev, uploading any supplied base or mipmap voxel data and recording its exact VRAM footprint in [Resources]. It returns [gpu.ErrUnsupported] when dev has no 3D textures or its samplers cannot read desc.Format.
func UploadTexture3D(cx *core.Scope, dev *gpu.Device, desc Texture3DDesc) (*GPUTexture3D, error) {
	if err := desc.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidTexture)
	}
	if !dev.SupportsTexture3D() {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: 3D textures are not supported on this device (Device.SupportsTexture3D is false)"}
	}
	limits := dev.Limits()
	if maxDim := limits.MaxTextureDimension3D; maxDim > 0 && (desc.Width > maxDim || desc.Height > maxDim || desc.Depth > maxDim) {
		return nil, fmt.Errorf("%w: 3D texture dimensions %dx%dx%d exceed MaxTextureDimension3D %d", ErrInvalidTexture, desc.Width, desc.Height, desc.Depth, maxDim)
	}
	format := desc.effectiveFormat()
	if !samplerReadsFormat(dev, format) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: samplers cannot read 3D texture format %s on this device", format)}
	}
	mipLevels := desc.effectiveMipLevels()
	label := desc.Label
	if label == "" {
		label = "render3d.texture3d"
	}
	usage := desc.Usage
	if usage == 0 {
		usage = gpu.TextureSampled | gpu.TextureCopyDst
	} else if len(desc.Data) > 0 || len(desc.Mips) > 0 {
		usage |= gpu.TextureCopyDst
	}

	owner := ownedChildScope(cx)
	var (
		tex *gpu.Texture
		err error
	)
	runInScope(owner, func() {
		tex, err = dev.CreateTexture(owner, gpu.TextureDesc{
			Label:     label,
			Dimension: gpu.Dim3D,
			Width:     desc.Width,
			Height:    desc.Height,
			Depth:     desc.Depth,
			Layers:    1,
			MipLevels: mipLevels,
			Format:    format,
			Usage:     usage,
			Retained:  desc.Retained,
		})
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}

	bpp := uncompressedFormatBytesPerPixel(format)
	if len(desc.Data) > 0 {
		bpr, rpi, _ := validate3DBoxLayout(desc.Width, desc.Height, desc.Depth, bpp, desc.BytesPerRow, desc.RowsPerImage, len(desc.Data))
		dev.WriteTextureRegion(gpu.TextureWrite{
			Texture:  tex,
			MipLevel: 0,
			Width:    desc.Width,
			Height:   desc.Height,
			Depth:    desc.Depth,
		}, desc.Data, gpu.DataLayout{
			BytesPerRow:  bpr,
			RowsPerImage: rpi,
		})
	} else if len(desc.Mips) > 0 {
		for lvl, m := range desc.Mips {
			mw, mh, md := gpu.MipSize3D(desc.Width, desc.Height, desc.Depth, uint32(lvl))
			bpr, rpi, _ := validate3DBoxLayout(mw, mh, md, bpp, m.BytesPerRow, m.RowsPerImage, len(m.Data))
			dev.WriteTextureRegion(gpu.TextureWrite{
				Texture:  tex,
				MipLevel: uint32(lvl),
				Width:    mw,
				Height:   mh,
				Depth:    md,
			}, m.Data, gpu.DataLayout{
				BytesPerRow:  bpr,
				RowsPerImage: rpi,
			})
		}
	}

	gt := &GPUTexture3D{
		tex:       tex,
		owner:     owner,
		width:     desc.Width,
		height:    desc.Height,
		depth:     desc.Depth,
		mipLevels: mipLevels,
		format:    format,
		label:     label,
		retained:  desc.Retained,
	}
	runInScope(owner, func() {
		gt.trackID = trackGPUResource(owner, GPUResource{
			Label:  label,
			Kind:   GPUResourceTexture,
			Bytes:  gt.ByteSize(),
			Format: format.String(),
			Owner:  "texture3d",
		})
	})
	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = gt.Close()
			})
		})
	}
	return gt, nil
}

// WrapGPUTexture3D wraps an existing live single-sampled [gpu.Dim3D] texture with
// [gpu.TextureSampled] usage in a non-owning [*GPUTexture3D]. Calling [GPUTexture3D.Close]
// detaches the wrapper without closing tex.
func WrapGPUTexture3D(tex *gpu.Texture) (*GPUTexture3D, error) {
	if tex == nil || !tex.Valid() {
		return nil, fmt.Errorf("%w: texture is nil or not valid", ErrInvalidTexture)
	}
	desc := tex.Desc()
	if desc.Dimension != gpu.Dim3D {
		return nil, fmt.Errorf("%w: WrapGPUTexture3D requires Dim3D texture, got dimension %d", ErrInvalidTexture, desc.Dimension)
	}
	if desc.Width == 0 || desc.Height == 0 || desc.Depth == 0 {
		return nil, fmt.Errorf("%w: 3D texture dimensions %dx%dx%d must be positive", ErrInvalidTexture, desc.Width, desc.Height, desc.Depth)
	}
	if desc.Format == gpu.FormatUndefined {
		return nil, fmt.Errorf("%w: texture format is undefined", ErrInvalidTexture)
	}
	if desc.Format.IsDepthStencil() {
		return nil, fmt.Errorf("%w: WrapGPUTexture2DArray does not support depth/stencil format %s", ErrInvalidTexture, desc.Format)
	}
	if desc.SampleCount > 1 {
		return nil, fmt.Errorf("%w: WrapGPUTexture3D does not support multisampled textures (SampleCount=%d)", ErrInvalidTexture, desc.SampleCount)
	}
	if desc.Usage&gpu.TextureSampled == 0 {
		return nil, fmt.Errorf("%w: WrapGPUTexture3D requires TextureSampled usage", ErrInvalidTexture)
	}
	return &GPUTexture3D{
		tex:       tex,
		width:     desc.Width,
		height:    desc.Height,
		depth:     desc.Depth,
		mipLevels: max(desc.MipLevels, 1),
		format:    desc.Format,
		label:     desc.Label,
		retained:  desc.Retained,
		nonOwning: true,
	}, nil
}

// UpdateBox copies tightly packed voxel bytes in data into the 3D sub-box
// [x, x+w) x [y, y+h) x [z, z+d) of mip level mip without disturbing surrounding voxels
// and without submitting a command buffer.
func (t *GPUTexture3D) UpdateBox(dev *gpu.Device, mip, x, y, z, w, h, d uint32, data []byte) error {
	if t == nil || !t.Valid() {
		return fmt.Errorf("%w: 3D texture is not valid", ErrInvalidTexture)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if t.tex.Imported() {
		return fmt.Errorf("%w: cannot write to an imported external texture", ErrInvalidTexture)
	}
	td := t.tex.Desc()
	if td.Dimension != gpu.Dim3D {
		return fmt.Errorf("%w: UpdateBox requires a Dim3D texture", ErrInvalidTexture)
	}
	if td.Usage&gpu.TextureCopyDst == 0 {
		return fmt.Errorf("%w: 3D texture does not allow writes (missing TextureCopyDst usage)", ErrInvalidTexture)
	}
	if mip >= t.mipLevels {
		return fmt.Errorf("%w: mip level %d out of range [0, %d)", ErrInvalidTexture, mip, t.mipLevels)
	}
	if w == 0 || h == 0 || d == 0 {
		return fmt.Errorf("%w: UpdateBox size %dx%dx%d must be positive", ErrInvalidTexture, w, h, d)
	}
	mw, mh, md := gpu.MipSize3D(t.width, t.height, t.depth, mip)
	if uint64(x)+uint64(w) > uint64(mw) || uint64(y)+uint64(h) > uint64(mh) || uint64(z)+uint64(d) > uint64(md) {
		return fmt.Errorf("%w: UpdateBox (%d,%d,%d)+%dx%dx%d exceeds mip %d dimensions %dx%dx%d", ErrInvalidTexture, x, y, z, w, h, d, mip, mw, mh, md)
	}
	bpp, err := validateUncompressedTextureFormat(t.format)
	if err != nil {
		return fmt.Errorf("%w: UpdateBox %v", ErrInvalidTexture, err)
	}
	if len(data) == 0 {
		return fmt.Errorf("%w: UpdateBox data must not be empty", ErrInvalidTexture)
	}
	bpr, rpi, err := validate3DBoxLayout(w, h, d, bpp, 0, 0, len(data))
	if err != nil {
		return err
	}
	need := uint64(bpr) * uint64(rpi) * uint64(d)
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture:  t.tex,
		MipLevel: mip,
		OriginX:  x,
		OriginY:  y,
		OriginZ:  z,
		Width:    w,
		Height:   h,
		Depth:    d,
	}, data[:need], gpu.DataLayout{
		BytesPerRow:  bpr,
		RowsPerImage: rpi,
	})
	return nil
}

// Texture returns the underlying [gpu.Dim3D] texture, or nil for a nil or closed receiver.
func (t *GPUTexture3D) Texture() *gpu.Texture {
	if t == nil || t.closed {
		return nil
	}
	return t.tex
}

// Width returns the base level width in texels, or zero for a nil receiver.
func (t *GPUTexture3D) Width() uint32 {
	if t == nil {
		return 0
	}
	return t.width
}

// Height returns the base level height in texels, or zero for a nil receiver.
func (t *GPUTexture3D) Height() uint32 {
	if t == nil {
		return 0
	}
	return t.height
}

// Depth returns the base level volume depth in texels, or zero for a nil receiver.
func (t *GPUTexture3D) Depth() uint32 {
	if t == nil {
		return 0
	}
	return t.depth
}

// MipLevels returns the number of allocated 3D mipmap levels, or zero for a nil receiver.
func (t *GPUTexture3D) MipLevels() uint32 {
	if t == nil {
		return 0
	}
	return t.mipLevels
}

// MipSize returns the (width, height, depth) in texels of mip level mip, or (0, 0, 0) if out of range.
func (t *GPUTexture3D) MipSize(mip uint32) (uint32, uint32, uint32) {
	if t == nil || mip >= t.mipLevels || t.width == 0 || t.height == 0 || t.depth == 0 {
		return 0, 0, 0
	}
	return gpu.MipSize3D(t.width, t.height, t.depth, mip)
}

// Format returns the GPU texture format, or [gpu.FormatUndefined] for a nil receiver.
func (t *GPUTexture3D) Format() gpu.TextureFormat {
	if t == nil {
		return gpu.FormatUndefined
	}
	return t.format
}

// SRGB reports whether t decodes sRGB RGB channels to linear light when sampled.
func (t *GPUTexture3D) SRGB() bool {
	return t != nil && t.format.IsSRGB()
}

// Owned reports whether t owns its underlying [*gpu.Texture] and releases it on [GPUTexture3D.Close].
func (t *GPUTexture3D) Owned() bool {
	return t != nil && !t.nonOwning
}

// Valid reports whether t is open and its underlying GPU texture belongs to a live device.
func (t *GPUTexture3D) Valid() bool {
	if t == nil || t.closed || t.tex == nil {
		return false
	}
	return t.tex.Valid()
}

// ByteSize returns the total GPU memory occupied by all allocated 3D mipmap levels,
// for [RenderStats], [Budget], and [Resources] accounting. It is zero for a nil or closed receiver.
func (t *GPUTexture3D) ByteSize() uint64 {
	if t == nil || t.closed || t.width == 0 || t.height == 0 || t.depth == 0 {
		return 0
	}
	var total uint64
	for lvl := range max(t.mipLevels, 1) {
		mw, mh, md := gpu.MipSize3D(t.width, t.height, t.depth, lvl)
		total += t.format.ByteSize(mw, mh) * uint64(md)
	}
	return total
}

// Close releases the underlying 3D GPU texture and removes its [Resources] entry
// immediately rather than waiting for its owning scope to dispose (or detaches a
// non-owning wrapper from [WrapGPUTexture3D]). Safe to call on nil or more than once.
func (t *GPUTexture3D) Close() error {
	if t == nil || t.closed {
		return nil
	}
	t.closed = true
	untrackGPUResource(t.trackID)
	t.trackID = 0
	tex := t.tex
	t.tex = nil
	owner := t.owner
	t.owner = nil
	if t.nonOwning {
		return nil
	}
	var err error
	if tex != nil {
		err = tex.Close()
	}
	disposeScope(owner)
	return err
}

// Texture2DArrayMip holds packed texel or compressed-block bytes for one mip level
// of one layer in a 2D texture array.
type Texture2DArrayMip struct {
	Data        []byte
	BytesPerRow uint32 // 0 means tightly packed for the mip width and format
}

// Texture2DArrayDesc configures [UploadTexture2DArray].
type Texture2DArrayDesc struct {
	// Label names the 2D array texture in GPU capture tools and [Resources].
	Label string
	// Width, Height, and Layers are the base level dimensions and array layer count; all three must be positive.
	Width  uint32
	Height uint32
	Layers uint32
	// Format selects the texture format. Zero ([gpu.FormatUndefined]) defaults to [gpu.FormatRGBA8Unorm]. Depth/stencil and import-only formats are rejected.
	Format gpu.TextureFormat
	// MipLevels sets the number of mipmap levels per layer. Zero defaults to 1 (or the maximum mip count provided in LayerMips).
	MipLevels uint32
	// Data optionally supplies all Layers of mip level 0 concatenated sequentially (each layer tightly packed or strided by BytesPerRow). Mutually exclusive with LayerData and LayerMips.
	Data []byte
	// BytesPerRow optionally sets the byte stride between consecutive rows (or block-rows) in Data (0 means tightly packed).
	BytesPerRow uint32
	// LayerData optionally supplies mip level 0 bytes per layer (len(LayerData) must equal Layers). Mutually exclusive with Data and LayerMips.
	LayerData [][]byte
	// LayerMips optionally supplies explicit mip chains per layer: LayerMips[layer][mip] (len(LayerMips) must equal Layers). Mutually exclusive with Data and LayerData.
	LayerMips [][]Texture2DArrayMip
	// Usage overrides the GPU texture usage flags. Zero defaults to [gpu.TextureSampled] | [gpu.TextureCopyDst]; [gpu.TextureCopyDst] is always added when uploading initial data.
	Usage gpu.TextureUsage
	// Retained keeps a CPU shadow copy inside NSGo so the 2D array texture and its uploaded writes are recreated automatically after a GPU device loss.
	Retained bool
}

func (d Texture2DArrayDesc) effectiveFormat() gpu.TextureFormat {
	if d.Format == gpu.FormatUndefined {
		return gpu.FormatRGBA8Unorm
	}
	return d.Format
}

func (d Texture2DArrayDesc) effectiveMipLevels() uint32 {
	if d.MipLevels > 0 {
		return d.MipLevels
	}
	maxSeen := uint32(1)
	for _, mips := range d.LayerMips {
		if uint32(len(mips)) > maxSeen {
			maxSeen = uint32(len(mips))
		}
	}
	return maxSeen
}

func (d Texture2DArrayDesc) hasInitialData() bool {
	return len(d.Data) > 0 || len(d.LayerData) > 0 || len(d.LayerMips) > 0
}

// Validate checks dimensions, layer count, format, mip chain bounds, and byte buffer
// sizes for d. Every error wraps [ErrInvalidTexture].
func (d Texture2DArrayDesc) Validate() error {
	if d.Width == 0 || d.Height == 0 {
		return fmt.Errorf("%w: 2D array texture dimensions %dx%d must be positive", ErrInvalidTexture, d.Width, d.Height)
	}
	if d.Layers == 0 {
		return fmt.Errorf("%w: 2D array texture Layers must be positive", ErrInvalidTexture)
	}
	format := d.effectiveFormat()
	bw, bh, bpb, err := validateArrayTextureFormat(format, d.Width, d.Height)
	if err != nil {
		return fmt.Errorf("%w: 2D array texture %v", ErrInvalidTexture, err)
	}
	if format.IsCompressed() && d.Usage&gpu.TextureRenderAttachment != 0 {
		return fmt.Errorf("%w: compressed 2D array texture format %s cannot have TextureRenderAttachment usage", ErrInvalidTexture, format)
	}
	sources := 0
	if len(d.Data) > 0 {
		sources++
	}
	if len(d.LayerData) > 0 {
		sources++
	}
	if len(d.LayerMips) > 0 {
		sources++
	}
	if sources > 1 {
		return fmt.Errorf("%w: Data, LayerData, and LayerMips are mutually exclusive", ErrInvalidTexture)
	}
	mipLevels := d.effectiveMipLevels()
	maxMips := gpu.MaxMipLevels(d.Width, d.Height)
	if mipLevels > maxMips {
		return fmt.Errorf("%w: 2D array texture mip levels %d exceed maximum %d for %dx%d", ErrInvalidTexture, mipLevels, maxMips, d.Width, d.Height)
	}
	if len(d.Data) > 0 {
		srcRow, unitsY, tightRow, err := validate2DLevelLayout(d.Width, d.Height, bw, bh, bpb, d.BytesPerRow, len(d.Data))
		if err != nil {
			return fmt.Errorf("mip level 0: %w", err)
		}
		// Overflow-safe check for (Layers-1)*layerStride + minLast <= len(d.Data).
		layerStride := uint64(srcRow) * uint64(unitsY)
		minLast := uint64(unitsY-1)*uint64(srcRow) + uint64(tightRow)
		avail := uint64(len(d.Data))
		if avail < minLast {
			return fmt.Errorf("%w: 2D array Data has %d bytes, need at least %d for %dx%d", ErrInvalidTexture, len(d.Data), minLast, d.Width, d.Height)
		}
		if d.Layers > 1 {
			rem := avail - minLast
			if layerStride == 0 || uint64(d.Layers-1) > rem/layerStride {
				if layerStride > 0 && uint64(d.Layers-1) <= (math.MaxUint64-minLast)/layerStride {
					need := uint64(d.Layers-1)*layerStride + minLast
					return fmt.Errorf("%w: 2D array Data has %d bytes, need at least %d for %d layers of %dx%d", ErrInvalidTexture, len(d.Data), need, d.Layers, d.Width, d.Height)
				}
				return fmt.Errorf("%w: 2D array Data has %d bytes, too small for %d layers of %dx%d", ErrInvalidTexture, len(d.Data), d.Layers, d.Width, d.Height)
			}
		}
	}
	if len(d.LayerData) > 0 {
		if uint64(len(d.LayerData)) != uint64(d.Layers) {
			return fmt.Errorf("%w: LayerData has %d entries, want %d layers", ErrInvalidTexture, len(d.LayerData), d.Layers)
		}
		for layer, buf := range d.LayerData {
			if _, _, _, err := validate2DLevelLayout(d.Width, d.Height, bw, bh, bpb, 0, len(buf)); err != nil {
				return fmt.Errorf("layer %d mip 0: %w", layer, err)
			}
		}
	}
	if len(d.LayerMips) > 0 {
		if uint64(len(d.LayerMips)) != uint64(d.Layers) {
			return fmt.Errorf("%w: LayerMips has %d entries, want %d layers", ErrInvalidTexture, len(d.LayerMips), d.Layers)
		}
		for layer, mips := range d.LayerMips {
			if len(mips) == 0 {
				return fmt.Errorf("%w: layer %d must include at least one mip level", ErrInvalidTexture, layer)
			}
			if uint64(len(mips)) > uint64(mipLevels) {
				return fmt.Errorf("%w: layer %d provides %d mip levels exceeding MipLevels %d", ErrInvalidTexture, layer, len(mips), mipLevels)
			}
			for lvl, m := range mips {
				mw, mh := gpu.MipSize(d.Width, d.Height, uint32(lvl))
				if _, _, _, err := validate2DLevelLayout(mw, mh, bw, bh, bpb, m.BytesPerRow, len(m.Data)); err != nil {
					return fmt.Errorf("layer %d mip %d: %w", layer, lvl, err)
				}
			}
		}
	}
	return nil
}

// GPUTexture2DArray is a scope-owned 2D texture array ([gpu.Dim2DArray]) on an NSGo
// [gpu.Device], sampleable from WGSL as texture_2d_array<f32> (for layered terrain/material
// atlases, sprite sheets without seam bleeding, and cascaded data arrays).
//
// Textures created by [UploadTexture2DArray] belong to an internal child of the [*core.Scope]
// passed at upload and are released when that scope is disposed or earlier via
// [GPUTexture2DArray.Close]. Non-owning wrappers returned by [WrapGPUTexture2DArray] detach
// on Close without closing the caller's underlying [*gpu.Texture]. Use it from the engine
// goroutine, like the [gpu.Device] it came from.
type GPUTexture2DArray struct {
	tex       *gpu.Texture
	owner     *core.Scope
	width     uint32
	height    uint32
	layers    uint32
	mipLevels uint32
	format    gpu.TextureFormat
	label     string
	trackID   uint64
	retained  bool
	nonOwning bool
	closed    bool
}

// UploadTexture2DArray validates desc and allocates a [gpu.Dim2DArray] texture on dev, uploading any supplied per-layer or mip-chain payloads and recording its exact VRAM footprint in [Resources]. It returns [gpu.ErrUnsupported] when dev's samplers cannot read desc.Format.
func UploadTexture2DArray(cx *core.Scope, dev *gpu.Device, desc Texture2DArrayDesc) (*GPUTexture2DArray, error) {
	if err := desc.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidTexture)
	}
	limits := dev.Limits()
	if maxDim := limits.MaxTextureDimension2D; maxDim > 0 && (desc.Width > maxDim || desc.Height > maxDim) {
		return nil, fmt.Errorf("%w: 2D array texture dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidTexture, desc.Width, desc.Height, maxDim)
	}
	if maxLayers := limits.MaxTextureArrayLayers; maxLayers > 0 && desc.Layers > maxLayers {
		return nil, fmt.Errorf("%w: 2D array layers %d exceed MaxTextureArrayLayers %d", ErrInvalidTexture, desc.Layers, maxLayers)
	}
	format := desc.effectiveFormat()
	if format.IsCompressed() {
		if !dev.SupportsCompressedFormat(format) {
			return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: compressed format %s is not supported on this device", format)}
		}
	} else if !samplerReadsFormat(dev, format) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: samplers cannot read 2D array texture format %s on this device", format)}
	}
	mipLevels := desc.effectiveMipLevels()
	label := desc.Label
	if label == "" {
		label = "render3d.texture2d_array"
	}
	usage := desc.Usage
	if usage == 0 {
		usage = gpu.TextureSampled | gpu.TextureCopyDst
	} else if desc.hasInitialData() {
		usage |= gpu.TextureCopyDst
	}

	owner := ownedChildScope(cx)
	var (
		tex *gpu.Texture
		err error
	)
	runInScope(owner, func() {
		tex, err = dev.CreateTexture(owner, gpu.TextureDesc{
			Label:     label,
			Dimension: gpu.Dim2DArray,
			Width:     desc.Width,
			Height:    desc.Height,
			Layers:    desc.Layers,
			MipLevels: mipLevels,
			Format:    format,
			Usage:     usage,
			Retained:  desc.Retained,
		})
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}

	bw, bh := format.BlockSize()
	bpb := format.BytesPerBlock()
	if len(desc.Data) > 0 {
		srcRow, unitsY, tightRow, _ := validate2DLevelLayout(desc.Width, desc.Height, bw, bh, bpb, desc.BytesPerRow, len(desc.Data))
		layerStride := uint64(srcRow) * uint64(unitsY)
		minLast := uint64(unitsY-1)*uint64(srcRow) + uint64(tightRow)
		for layer := uint32(0); layer < desc.Layers; layer++ {
			off := uint64(layer) * layerStride
			end := off + layerStride
			if end > uint64(len(desc.Data)) {
				end = off + minLast
			}
			write2DArrayMip(dev, tex, format, layer, 0, desc.Width, desc.Height, desc.Data[off:end], srcRow, unitsY)
		}
	} else if len(desc.LayerData) > 0 {
		srcRow, unitsY, _, _ := validate2DLevelLayout(desc.Width, desc.Height, bw, bh, bpb, 0, len(desc.LayerData[0]))
		for layer, buf := range desc.LayerData {
			write2DArrayMip(dev, tex, format, uint32(layer), 0, desc.Width, desc.Height, buf, srcRow, unitsY)
		}
	} else if len(desc.LayerMips) > 0 {
		for layer, mips := range desc.LayerMips {
			for lvl, m := range mips {
				mw, mh := gpu.MipSize(desc.Width, desc.Height, uint32(lvl))
				srcRow, unitsY, _, _ := validate2DLevelLayout(mw, mh, bw, bh, bpb, m.BytesPerRow, len(m.Data))
				write2DArrayMip(dev, tex, format, uint32(layer), uint32(lvl), mw, mh, m.Data, srcRow, unitsY)
			}
		}
	}

	gt := &GPUTexture2DArray{
		tex:       tex,
		owner:     owner,
		width:     desc.Width,
		height:    desc.Height,
		layers:    desc.Layers,
		mipLevels: mipLevels,
		format:    format,
		label:     label,
		retained:  desc.Retained,
	}
	runInScope(owner, func() {
		gt.trackID = trackGPUResource(owner, GPUResource{
			Label:  label,
			Kind:   GPUResourceTexture,
			Bytes:  gt.ByteSize(),
			Format: format.String(),
			Owner:  "texture2d_array",
		})
	})
	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = gt.Close()
			})
		})
	}
	return gt, nil
}

// WrapGPUTexture2DArray wraps an existing live single-sampled [gpu.Dim2DArray] texture
// with [gpu.TextureSampled] usage in a non-owning [*GPUTexture2DArray]. Calling
// [GPUTexture2DArray.Close] detaches the wrapper without closing tex.
func WrapGPUTexture2DArray(tex *gpu.Texture) (*GPUTexture2DArray, error) {
	if tex == nil || !tex.Valid() {
		return nil, fmt.Errorf("%w: texture is nil or not valid", ErrInvalidTexture)
	}
	desc := tex.Desc()
	if desc.Dimension != gpu.Dim2DArray {
		return nil, fmt.Errorf("%w: WrapGPUTexture2DArray requires Dim2DArray texture, got dimension %d", ErrInvalidTexture, desc.Dimension)
	}
	if desc.Width == 0 || desc.Height == 0 {
		return nil, fmt.Errorf("%w: 2D array texture dimensions %dx%d must be positive", ErrInvalidTexture, desc.Width, desc.Height)
	}
	if desc.Format == gpu.FormatUndefined {
		return nil, fmt.Errorf("%w: texture format is undefined", ErrInvalidTexture)
	}
	if desc.Format.IsDepthStencil() {
		return nil, fmt.Errorf("%w: WrapGPUTexture2DArray does not support depth/stencil format %s", ErrInvalidTexture, desc.Format)
	}
	if desc.SampleCount > 1 {
		return nil, fmt.Errorf("%w: WrapGPUTexture2DArray does not support multisampled textures (SampleCount=%d)", ErrInvalidTexture, desc.SampleCount)
	}
	if desc.Usage&gpu.TextureSampled == 0 {
		return nil, fmt.Errorf("%w: WrapGPUTexture2DArray requires TextureSampled usage", ErrInvalidTexture)
	}
	return &GPUTexture2DArray{
		tex:       tex,
		width:     desc.Width,
		height:    desc.Height,
		layers:    max(desc.Layers, 1),
		mipLevels: max(desc.MipLevels, 1),
		format:    desc.Format,
		label:     desc.Label,
		retained:  desc.Retained,
		nonOwning: true,
	}, nil
}

// UpdateLayer replaces all texels (or compressed blocks) of a single array layer and
// mip level with tightly packed bytes from data without submitting a command buffer.
func (t *GPUTexture2DArray) UpdateLayer(dev *gpu.Device, layer, mip uint32, data []byte) error {
	if t == nil || !t.Valid() {
		return fmt.Errorf("%w: 2D array texture is not valid", ErrInvalidTexture)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if t.tex.Imported() {
		return fmt.Errorf("%w: cannot write to an imported external texture", ErrInvalidTexture)
	}
	td := t.tex.Desc()
	if td.Dimension != gpu.Dim2DArray {
		return fmt.Errorf("%w: UpdateLayer requires a Dim2DArray texture", ErrInvalidTexture)
	}
	if td.Usage&gpu.TextureCopyDst == 0 {
		return fmt.Errorf("%w: 2D array texture does not allow writes (missing TextureCopyDst usage)", ErrInvalidTexture)
	}
	if layer >= t.layers {
		return fmt.Errorf("%w: array layer %d out of range [0, %d)", ErrInvalidTexture, layer, t.layers)
	}
	if mip >= t.mipLevels {
		return fmt.Errorf("%w: mip level %d out of range [0, %d)", ErrInvalidTexture, mip, t.mipLevels)
	}
	if len(data) == 0 {
		return fmt.Errorf("%w: UpdateLayer data must not be empty", ErrInvalidTexture)
	}
	mw, mh := gpu.MipSize(t.width, t.height, mip)
	bw, bh, bpb, err := validateArrayTextureFormat(t.format, t.width, t.height)
	if err != nil {
		return fmt.Errorf("%w: UpdateLayer %v", ErrInvalidTexture, err)
	}
	srcRow, unitsY, _, err := validate2DLevelLayout(mw, mh, bw, bh, bpb, 0, len(data))
	if err != nil {
		return err
	}
	need := uint64(srcRow) * uint64(unitsY)
	write2DArrayMip(dev, t.tex, t.format, layer, mip, mw, mh, data[:need], srcRow, unitsY)
	return nil
}

// UpdateLayerRect copies tightly packed uncompressed texel bytes from data into the
// sub-rectangle [x, x+w) x [y, y+h) of array layer layer at mip level mip without
// disturbing surrounding texels or submitting a command buffer.
func (t *GPUTexture2DArray) UpdateLayerRect(dev *gpu.Device, layer, mip, x, y, w, h uint32, data []byte) error {
	if t == nil || !t.Valid() {
		return fmt.Errorf("%w: 2D array texture is not valid", ErrInvalidTexture)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if t.tex.Imported() {
		return fmt.Errorf("%w: cannot write to an imported external texture", ErrInvalidTexture)
	}
	td := t.tex.Desc()
	if td.Dimension != gpu.Dim2DArray {
		return fmt.Errorf("%w: UpdateLayerRect requires a Dim2DArray texture", ErrInvalidTexture)
	}
	if td.Usage&gpu.TextureCopyDst == 0 {
		return fmt.Errorf("%w: 2D array texture does not allow writes (missing TextureCopyDst usage)", ErrInvalidTexture)
	}
	if layer >= t.layers {
		return fmt.Errorf("%w: array layer %d out of range [0, %d)", ErrInvalidTexture, layer, t.layers)
	}
	if mip >= t.mipLevels {
		return fmt.Errorf("%w: mip level %d out of range [0, %d)", ErrInvalidTexture, mip, t.mipLevels)
	}
	if w == 0 || h == 0 {
		return fmt.Errorf("%w: UpdateLayerRect size %dx%d must be positive", ErrInvalidTexture, w, h)
	}
	mw, mh := gpu.MipSize(t.width, t.height, mip)
	if uint64(x)+uint64(w) > uint64(mw) || uint64(y)+uint64(h) > uint64(mh) {
		return fmt.Errorf("%w: UpdateLayerRect (%d,%d)+%dx%d exceeds mip %d dimensions %dx%d", ErrInvalidTexture, x, y, w, h, mip, mw, mh)
	}
	bpp, err := validateUncompressedTextureFormat(t.format)
	if err != nil {
		return fmt.Errorf("%w: UpdateLayerRect %v", ErrInvalidTexture, err)
	}
	if len(data) == 0 {
		return fmt.Errorf("%w: UpdateLayerRect data must not be empty", ErrInvalidTexture)
	}
	rowBytes := uint64(w) * uint64(bpp)
	if rowBytes > math.MaxUint32 {
		return fmt.Errorf("%w: UpdateLayerRect row width %d exceeds uint32 range", ErrInvalidTexture, rowBytes)
	}
	need := rowBytes * uint64(h)
	if uint64(len(data)) < need {
		return fmt.Errorf("%w: UpdateLayerRect data has %d bytes, need at least %d", ErrInvalidTexture, len(data), need)
	}
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture:    t.tex,
		MipLevel:   mip,
		ArrayLayer: layer,
		OriginX:    x,
		OriginY:    y,
		Width:      w,
		Height:     h,
	}, data[:need], gpu.DataLayout{
		BytesPerRow:  uint32(rowBytes),
		RowsPerImage: h,
	})
	return nil
}

// Texture returns the underlying [gpu.Dim2DArray] texture, or nil for a nil or closed receiver.
func (t *GPUTexture2DArray) Texture() *gpu.Texture {
	if t == nil || t.closed {
		return nil
	}
	return t.tex
}

// Width returns the base level width in texels, or zero for a nil receiver.
func (t *GPUTexture2DArray) Width() uint32 {
	if t == nil {
		return 0
	}
	return t.width
}

// Height returns the base level height in texels, or zero for a nil receiver.
func (t *GPUTexture2DArray) Height() uint32 {
	if t == nil {
		return 0
	}
	return t.height
}

// Layers returns the number of array layers, or zero for a nil receiver.
func (t *GPUTexture2DArray) Layers() uint32 {
	if t == nil {
		return 0
	}
	return t.layers
}

// MipLevels returns the number of allocated mipmap levels per layer, or zero for a nil receiver.
func (t *GPUTexture2DArray) MipLevels() uint32 {
	if t == nil {
		return 0
	}
	return t.mipLevels
}

// MipSize returns the (width, height) in texels of mip level mip, or (0, 0) if out of range.
func (t *GPUTexture2DArray) MipSize(mip uint32) (uint32, uint32) {
	if t == nil || mip >= t.mipLevels || t.width == 0 || t.height == 0 {
		return 0, 0
	}
	return gpu.MipSize(t.width, t.height, mip)
}

// Format returns the GPU texture format, or [gpu.FormatUndefined] for a nil receiver.
func (t *GPUTexture2DArray) Format() gpu.TextureFormat {
	if t == nil {
		return gpu.FormatUndefined
	}
	return t.format
}

// SRGB reports whether t decodes sRGB RGB channels to linear light when sampled.
func (t *GPUTexture2DArray) SRGB() bool {
	return t != nil && t.format.IsSRGB()
}

// Owned reports whether t owns its underlying [*gpu.Texture] and releases it on [GPUTexture2DArray.Close].
func (t *GPUTexture2DArray) Owned() bool {
	return t != nil && !t.nonOwning
}

// Valid reports whether t is open and its underlying GPU texture belongs to a live device.
func (t *GPUTexture2DArray) Valid() bool {
	if t == nil || t.closed || t.tex == nil {
		return false
	}
	return t.tex.Valid()
}

// ByteSize returns the total GPU memory occupied by all layers and mipmap levels,
// for [RenderStats], [Budget], and [Resources] accounting. It is zero for a nil or closed receiver.
func (t *GPUTexture2DArray) ByteSize() uint64 {
	if t == nil || t.closed || t.width == 0 || t.height == 0 || t.layers == 0 {
		return 0
	}
	var perLayer uint64
	for lvl := range max(t.mipLevels, 1) {
		mw, mh := gpu.MipSize(t.width, t.height, lvl)
		perLayer += t.format.ByteSize(mw, mh)
	}
	return perLayer * uint64(t.layers)
}

// Close releases the underlying 2D array GPU texture and removes its [Resources] entry
// immediately rather than waiting for its owning scope to dispose (or detaches a
// non-owning wrapper from [WrapGPUTexture2DArray]). Safe to call on nil or more than once.
func (t *GPUTexture2DArray) Close() error {
	if t == nil || t.closed {
		return nil
	}
	t.closed = true
	untrackGPUResource(t.trackID)
	t.trackID = 0
	tex := t.tex
	t.tex = nil
	owner := t.owner
	t.owner = nil
	if t.nonOwning {
		return nil
	}
	var err error
	if tex != nil {
		err = tex.Close()
	}
	disposeScope(owner)
	return err
}

// DepthTextureBindingLayout creates a bind group layout with a fragment-visible sampled
// depth texture (texture_depth_2d) at binding 0 and either a regular sampler
// (comparison == false) or a comparison sampler (comparison == true) at binding 1.
func DepthTextureBindingLayout(cx *core.Scope, dev *gpu.Device, comparison bool) (*gpu.BindGroupLayout, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidTexture)
	}
	sampType := gpu.BindingSampler
	if comparison {
		sampType = gpu.BindingComparisonSampler
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	runInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.depth_texture",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: sampType},
			},
		})
	})
	return layout, err
}

// BindDepthTexture creates a bind group matching [DepthTextureBindingLayout] (or any
// compatible 2-entry layout), binding a single-sampled depth [*GPUTexture] (such as
// [RenderTexture.DepthGPUTexture]) at binding 0 and samp at binding 1.
func BindDepthTexture(cx *core.Scope, dev *gpu.Device, layout *gpu.BindGroupLayout, tex *GPUTexture, samp *GPUSampler) (*gpu.BindGroup, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidTexture)
	}
	if layout == nil || !layout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid depth texture bind group layout"}
	}
	if !tex.Valid() {
		return nil, fmt.Errorf("%w: depth texture is not valid", ErrInvalidTexture)
	}
	if err := validateSampleableDepthTexture(tex.tex); err != nil {
		return nil, err
	}
	if !samp.Valid() {
		return nil, fmt.Errorf("%w: sampler is not valid", ErrInvalidSampler)
	}
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(cx, func() {
		bg, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:  "render3d.depth_texture",
			Layout: layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: tex.tex},
				{Binding: 1, Sampler: samp.sampler},
			},
		})
	})
	return bg, err
}

func validateSampleableDepthTexture(tex *gpu.Texture) error {
	if tex == nil || !tex.Valid() {
		return fmt.Errorf("%w: depth texture is not valid", ErrInvalidTexture)
	}
	td := tex.Desc()
	if !td.Format.IsDepth() {
		return fmt.Errorf("%w: expected a depth texture format, got %s", ErrInvalidTexture, td.Format)
	}
	if td.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: depth texture must be Dim2D, got dimension %d", ErrInvalidTexture, td.Dimension)
	}
	if td.SampleCount > 1 {
		return fmt.Errorf("%w: sampleable depth texture must be single-sampled (SampleCount=%d)", ErrInvalidTexture, td.SampleCount)
	}
	if td.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: depth texture requires TextureSampled usage", ErrInvalidTexture)
	}
	return nil
}

func uncompressedFormatBytesPerPixel(format gpu.TextureFormat) uint32 {
	if format == gpu.FormatUndefined || format.IsDepthStencil() || format.IsCompressed() {
		return 0
	}
	if format == gpu.FormatR16Unorm || format == gpu.FormatRG16Unorm {
		return 0
	}
	bw, bh := format.BlockSize()
	if bw != 1 || bh != 1 {
		return 0
	}
	return format.BytesPerBlock()
}

func validateUncompressedTextureFormat(format gpu.TextureFormat) (uint32, error) {
	if format == gpu.FormatUndefined {
		return 0, fmt.Errorf("format must be specified")
	}
	if format.IsDepthStencil() {
		return 0, fmt.Errorf("format %s is depth/stencil and cannot be uploaded from CPU bytes", format)
	}
	if format.IsCompressed() {
		return 0, fmt.Errorf("format %s is compressed and not supported for this operation", format)
	}
	if format == gpu.FormatR16Unorm || format == gpu.FormatRG16Unorm {
		return 0, fmt.Errorf("format %s is import-only", format)
	}
	bpp := uncompressedFormatBytesPerPixel(format)
	if bpp == 0 {
		return 0, fmt.Errorf("unsupported format %s", format)
	}
	return bpp, nil
}

func validateArrayTextureFormat(format gpu.TextureFormat, w, h uint32) (bw, bh, bpb uint32, err error) {
	if format == gpu.FormatUndefined {
		return 0, 0, 0, fmt.Errorf("format must be specified")
	}
	if format.IsDepthStencil() {
		return 0, 0, 0, fmt.Errorf("format %s is depth/stencil and cannot be uploaded from CPU bytes", format)
	}
	if format == gpu.FormatR16Unorm || format == gpu.FormatRG16Unorm {
		return 0, 0, 0, fmt.Errorf("format %s is import-only", format)
	}
	bw, bh = format.BlockSize()
	bpb = format.BytesPerBlock()
	if bw == 0 || bh == 0 || bpb == 0 {
		return 0, 0, 0, fmt.Errorf("unsupported format %s", format)
	}
	if format.IsCompressed() && (w%bw != 0 || h%bh != 0) {
		return 0, 0, 0, fmt.Errorf("compressed dimensions %dx%d must be multiples of block size %dx%d", w, h, bw, bh)
	}
	return bw, bh, bpb, nil
}

func validate3DBoxLayout(w, h, d, bpp, bytesPerRow, rowsPerImage uint32, dataLen int) (uint32, uint32, error) {
	tightRow := uint64(w) * uint64(bpp)
	if tightRow > math.MaxUint32 {
		return 0, 0, fmt.Errorf("%w: row width %d exceeds uint32 range", ErrInvalidTexture, tightRow)
	}
	stride := tightRow
	if bytesPerRow > 0 {
		if uint64(bytesPerRow) < tightRow {
			return 0, 0, fmt.Errorf("%w: BytesPerRow %d is smaller than row width %d", ErrInvalidTexture, bytesPerRow, tightRow)
		}
		stride = uint64(bytesPerRow)
	}
	sliceRows := uint64(h)
	if rowsPerImage > 0 {
		if uint64(rowsPerImage) < uint64(h) {
			return 0, 0, fmt.Errorf("%w: RowsPerImage %d is smaller than height %d", ErrInvalidTexture, rowsPerImage, h)
		}
		sliceRows = uint64(rowsPerImage)
	}
	// Overflow-safe check for (d-1)*stride*sliceRows + (h-1)*stride + tightRow <= dataLen.
	avail := uint64(dataLen)
	if avail < tightRow {
		return 0, 0, fmt.Errorf("%w: 3D voxel buffer has %d bytes, need at least %d", ErrInvalidTexture, dataLen, tightRow)
	}
	if h > 1 {
		rem := avail - tightRow
		if uint64(h-1) > rem/stride {
			return 0, 0, fmt.Errorf("%w: 3D voxel buffer has %d bytes, too small for %dx%dx%d", ErrInvalidTexture, dataLen, w, h, d)
		}
	}
	minSlice := uint64(h-1)*stride + tightRow
	if d > 1 {
		if stride > math.MaxUint64/sliceRows {
			return 0, 0, fmt.Errorf("%w: 3D slice stride overflows uint64", ErrInvalidTexture)
		}
		sliceStride := stride * sliceRows
		rem := avail - minSlice
		if uint64(d-1) > rem/sliceStride {
			if uint64(d-1) <= (math.MaxUint64-minSlice)/sliceStride {
				need := uint64(d-1)*sliceStride + minSlice
				return 0, 0, fmt.Errorf("%w: 3D voxel buffer has %d bytes, need at least %d for %dx%dx%d", ErrInvalidTexture, dataLen, need, w, h, d)
			}
			return 0, 0, fmt.Errorf("%w: 3D voxel buffer has %d bytes, too small for %dx%dx%d", ErrInvalidTexture, dataLen, w, h, d)
		}
	}
	return uint32(stride), uint32(sliceRows), nil
}

func validate2DLevelLayout(w, h, bw, bh, bpb, bytesPerRow uint32, dataLen int) (srcRow, unitsY, tightRow uint32, err error) {
	unitsX := (uint64(w) + uint64(bw) - 1) / uint64(bw)
	uY := (uint64(h) + uint64(bh) - 1) / uint64(bh)
	tRow := unitsX * uint64(bpb)
	if tRow > math.MaxUint32 || uY > math.MaxUint32 {
		return 0, 0, 0, fmt.Errorf("%w: row layout exceeds uint32 range", ErrInvalidTexture)
	}
	stride := tRow
	if bytesPerRow > 0 {
		if uint64(bytesPerRow) < tRow {
			return 0, 0, 0, fmt.Errorf("%w: BytesPerRow %d is smaller than tight row %d", ErrInvalidTexture, bytesPerRow, tRow)
		}
		stride = uint64(bytesPerRow)
	}
	avail := uint64(dataLen)
	if avail < tRow {
		return 0, 0, 0, fmt.Errorf("%w: texture buffer has %d bytes, need at least %d", ErrInvalidTexture, dataLen, tRow)
	}
	if uY > 1 {
		rem := avail - tRow
		if uY-1 > rem/stride {
			need := (uY-1)*stride + tRow
			return 0, 0, 0, fmt.Errorf("%w: texture buffer has %d bytes, need at least %d for %dx%d", ErrInvalidTexture, dataLen, need, w, h)
		}
	}
	return uint32(stride), uint32(uY), uint32(tRow), nil
}

func write2DArrayMip(dev *gpu.Device, tex *gpu.Texture, format gpu.TextureFormat, layer, mip, mw, mh uint32, data []byte, bytesPerRow, unitsY uint32) {
	if format.IsCompressed() {
		bw, _ := format.BlockSize()
		bpb := format.BytesPerBlock()
		tightRow := ((mw + bw - 1) / bw) * bpb
		tightSize := uint64(unitsY) * uint64(tightRow)
		var payload []byte
		if bytesPerRow != tightRow {
			packed := make([]byte, tightSize)
			for y := uint32(0); y < unitsY; y++ {
				si := uint64(y) * uint64(bytesPerRow)
				di := uint64(y) * uint64(tightRow)
				copy(packed[di:di+uint64(tightRow)], data[si:si+uint64(tightRow)])
			}
			payload = packed
			bytesPerRow = tightRow
		} else {
			// WriteTexture takes its bytes over; the caller keeps data and may reuse it as soon as this returns.
			payload = slices.Clone(data[:tightSize])
		}
		dev.WriteTexture(tex, gpu.TextureCopy{
			Texture:    tex,
			MipLevel:   mip,
			ArrayLayer: layer,
		}, payload, gpu.DataLayout{
			BytesPerRow:  bytesPerRow,
			RowsPerImage: unitsY,
		})
		return
	}
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture:    tex,
		MipLevel:   mip,
		ArrayLayer: layer,
		Width:      mw,
		Height:     mh,
	}, data, gpu.DataLayout{
		BytesPerRow:  bytesPerRow,
		RowsPerImage: mh,
	})
}
