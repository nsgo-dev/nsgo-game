package render3d

import (
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// KTX2FilterKey is the key of a KTX2 file's key/value data that holds the sampling filter the image's import settings ask for, "linear" or "nearest", as game assets and game tex write it from the filter of the image's sidecar.
const KTX2FilterKey = "game.filter"

// KTX2ColorSpace selects whether [LoadKTX2] and [StartLoadKTX2] keep the sRGB
// or linear transfer function declared by the KTX2 file or force sRGB or linear
// GPU sampling.
type KTX2ColorSpace uint8

const (
	// KTX2ColorSpaceAuto uses the sRGB or linear transfer function stored in the KTX2 container (default).
	KTX2ColorSpaceAuto KTX2ColorSpace = iota
	// KTX2ColorSpaceSRGB uploads the texture in an sRGB GPU format so the GPU decodes RGB to linear light on sample (for base color / albedo and emissive maps).
	KTX2ColorSpaceSRGB
	// KTX2ColorSpaceLinear uploads the texture in a linear GPU format (for normal, metallic-roughness and occlusion maps).
	KTX2ColorSpaceLinear
)

// KTX2Upload configures [LoadKTX2].
type KTX2Upload struct {
	// Label names the texture in GPU capture tools.
	Label string
	// Retained keeps a CPU copy of every mip level so NSGo recreates the texture after a device loss (see [gpu.TextureDesc].Retained).
	Retained bool
	// Sampler is the sampler the texture is drawn with before the file's filter is applied: its wrapping, LOD bounds and label are kept, and its filters are kept when the file names none.
	Sampler SamplerOptions
	// ForceRGBA8 uploads every level decoded to RGBA8 even when dev supports the file's block format or one a UASTC or ETC1S file could be transcoded to.
	ForceRGBA8 bool
	// ColorSpace overrides the KTX2 file's sRGB/linear flag when non-zero; [KTX2ColorSpaceAuto] (zero) uses the file's own transfer function.
	ColorSpace KTX2ColorSpace
	// Array uploads the file as a [gpu.Dim2DArray] texture with one layer per layer of the KTX2 texture array, a file that is not an array becoming a one-layer array, for a shader that samples it as a texture_2d_array. Without it a texture array of more than one layer is refused, since a texture_2d binding, which every material of this package samples, cannot hold one.
	Array bool
}

func resolveKTX2SRGB(fileSRGB bool, cs KTX2ColorSpace) (bool, error) {
	switch cs {
	case KTX2ColorSpaceAuto:
		return fileSRGB, nil
	case KTX2ColorSpaceSRGB:
		return true, nil
	case KTX2ColorSpaceLinear:
		return false, nil
	default:
		return false, fmt.Errorf("%w: unknown KTX2 color space %d", ErrInvalidTexture, cs)
	}
}

// LoadKTX2 uploads the 2D texture in data, a KTX2 file such as game assets and game tex write or a Basis Universal UASTC or BasisLZ/ETC1S file, to dev, scoped to cx, or with [KTX2Upload].Array the 2D texture array in it, and returns it with the sampler to draw it with: opts.Sampler with its filters set from the file's [KTX2FilterKey], as [KTX2Sampler] sets them, so an image's import settings decide whether it is drawn sharp or smooth.
//
// Every mip level the file holds is uploaded, in its sRGB or linear format, after undoing the file's BasisLZ, Zstandard or ZLIB supercompression. A block-compressed level (BC1, BC3, BC7, ETC2 RGB8 or RGBA8, or ASTC 4x4) is uploaded compressed when dev supports its format ([gpu.Device.SupportsCompressedFormat]) and otherwise decoded to RGBA8 on the CPU, so the texture loads on every backend. A BC4, BC5, EAC R11 or EAC RG11 level has no GPU format and is always decoded to RGBA8 on the CPU, with its red (and green) channel as stored, the other color channels 0 and alpha 255, so a level larger than 8192x8192 in one of them does not load. A UASTC or BasisLZ/ETC1S level is transcoded directly to the best block format dev supports, in the order BC7, BC1 for an opaque texture, BC3, ETC2 and ASTC 4x4, and decoded to RGBA8 when dev supports none of them or the base level's width or height is not a multiple of 4. To spread transcoding across several frames on single-threaded targets such as js/wasm, use [StartLoadKTX2] (or pass it to assets.Group.AddStepped).
//
// A file that is not a valid 2D KTX2 texture or texture array in one of those formats, such as a linear RGBA16F or RGBA32F file, a texture array without [KTX2Upload].Array, or a file whose filter is unknown returns an error wrapping [ErrInvalidTexture] before anything is created; a device error is returned as the [gpu.Error] NSGo reports.
func LoadKTX2(cx *core.Scope, dev *gpu.Device, data []byte, opts KTX2Upload) (*GPUTexture, SamplerOptions, error) {
	sampler, err := KTX2Sampler(data, opts.Sampler)
	if err != nil {
		return nil, SamplerOptions{}, err
	}
	t, err := decodeKTX2Texture(data, opts)
	if err != nil {
		return nil, SamplerOptions{}, err
	}
	srgb, err := resolveKTX2SRGB(t.SRGB, opts.ColorSpace)
	if err != nil {
		return nil, SamplerOptions{}, err
	}
	if dev == nil {
		return nil, SamplerOptions{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	target, format := ktx2Target(dev, t, srgb, opts.ForceRGBA8)
	// A level uploaded in its own format is written straight from t, which nothing else holds, rather than from the copy Transcode would make of it.
	levels := t.Levels
	if target != t.Format {
		if levels, err = t.Transcode(target); err != nil {
			return nil, SamplerOptions{}, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
		}
	}
	gt, err := uploadKTX2Levels(cx, dev, t.Width, t.Height, t.LayerCount(), levels, format, opts)
	if err != nil {
		return nil, SamplerOptions{}, err
	}
	return gt, sampler, nil
}

// KTX2Asset pairs the uploaded [*GPUTexture] and resolved [SamplerOptions]
// returned by [KTX2Loader.Result] when loading incrementally through
// assets.Group.AddStepped.
type KTX2Asset struct {
	Texture *GPUTexture
	Sampler SamplerOptions
}

// KTX2Loader incrementally transcodes and uploads a KTX2 texture across
// multiple time-budgeted [KTX2Loader.Step] calls so single-threaded targets
// such as js/wasm keep painting while loading. It satisfies assets.Stepper.
type KTX2Loader struct {
	cx      *core.Scope
	dev     *gpu.Device
	opts    KTX2Upload
	sampler SamplerOptions
	ktxTex  *ktx2.Texture
	format  gpu.TextureFormat
	tr      *ktx2.Transcoder

	done    bool
	closed  bool
	claimed bool
	gpuTex  *GPUTexture
	err     error
}

// StartLoadKTX2 validates and decodes the KTX2 container in data and prepares
// an incremental [KTX2Loader] for dev under cx. Call [KTX2Loader.Step] each
// frame with a time budget until it returns true, then retrieve the uploaded
// texture and sampler from [KTX2Loader.Texture] or [KTX2Loader.Result].
func StartLoadKTX2(cx *core.Scope, dev *gpu.Device, data []byte, opts KTX2Upload) (*KTX2Loader, error) {
	sampler, err := KTX2Sampler(data, opts.Sampler)
	if err != nil {
		return nil, err
	}
	t, err := decodeKTX2Texture(data, opts)
	if err != nil {
		return nil, err
	}
	srgb, err := resolveKTX2SRGB(t.SRGB, opts.ColorSpace)
	if err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	target, format := ktx2Target(dev, t, srgb, opts.ForceRGBA8)
	var tr *ktx2.Transcoder
	if target != t.Format {
		tr, err = t.NewTranscoder(target)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
		}
	}
	return &KTX2Loader{
		cx:      cx,
		dev:     dev,
		opts:    opts,
		sampler: sampler,
		ktxTex:  t,
		format:  format,
		tr:      tr,
	}, nil
}

// Step advances any pending transcoding for up to budget, uploads the mip
// levels to the GPU once ready, and returns true when loading has finished or
// failed.
func (l *KTX2Loader) Step(budget time.Duration) bool {
	if l == nil || l.done || l.closed {
		return true
	}
	var levels []ktx2.Level
	if l.tr != nil {
		if !l.tr.Step(budget) {
			return false
		}
		var err error
		levels, err = l.tr.Levels()
		if err != nil {
			l.err = fmt.Errorf("%w: %w", ErrInvalidTexture, err)
			l.done = true
			l.ktxTex = nil
			l.tr = nil
			return true
		}
	} else {
		levels = l.ktxTex.Levels
	}
	gt, err := uploadKTX2Levels(l.cx, l.dev, l.ktxTex.Width, l.ktxTex.Height, l.ktxTex.LayerCount(), levels, l.format, l.opts)
	l.ktxTex = nil
	l.tr = nil
	l.done = true
	if err != nil {
		l.err = err
		return true
	}
	l.gpuTex = gt
	return true
}

// Progress returns the fraction of transcoding/upload work completed in [0, 1].
func (l *KTX2Loader) Progress() float64 {
	if l == nil {
		return 1
	}
	if l.done {
		return 1
	}
	if l.tr == nil {
		return 0
	}
	return l.tr.Progress() * 0.95
}

// Texture returns the uploaded [*GPUTexture] and [SamplerOptions] once
// [KTX2Loader.Step] has returned true without error.
func (l *KTX2Loader) Texture() (*GPUTexture, SamplerOptions, error) {
	if l == nil {
		return nil, SamplerOptions{}, errors.New("render3d: nil KTX2Loader")
	}
	if l.err != nil {
		return nil, SamplerOptions{}, l.err
	}
	if l.closed {
		return nil, SamplerOptions{}, errors.New("render3d: KTX2Loader closed")
	}
	if !l.done {
		return nil, SamplerOptions{}, errors.New("render3d: KTX2 load not finished")
	}
	l.claimed = true
	return l.gpuTex, l.sampler, nil
}

// Result returns *KTX2Asset and any error so *KTX2Loader satisfies assets.Stepper.
func (l *KTX2Loader) Result() (any, error) {
	tex, samp, err := l.Texture()
	if err != nil {
		return nil, err
	}
	return &KTX2Asset{Texture: tex, Sampler: samp}, nil
}

// Close cancels an unfinished load and releases any uploaded texture that was
// not claimed via [KTX2Loader.Texture] or [KTX2Loader.Result].
func (l *KTX2Loader) Close() error {
	if l == nil || l.closed {
		return nil
	}
	l.closed = true
	l.ktxTex = nil
	l.tr = nil
	if l.gpuTex != nil && !l.claimed {
		err := l.gpuTex.Close()
		l.gpuTex = nil
		return err
	}
	return nil
}

// uploadKTX2Levels uploads levels, each holding the image of every one of layers back to back, as a 2D texture, or as a 2D texture array when opts.Array is set.
func uploadKTX2Levels(cx *core.Scope, dev *gpu.Device, width, height, layers int, levels []ktx2.Level, format gpu.TextureFormat, opts KTX2Upload) (*GPUTexture, error) {
	w, ht := uint32(width), uint32(height)
	label := opts.Label
	if label == "" {
		label = "render3d.ktx2"
	}
	desc := gpu.TextureDesc{
		Label:     label,
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    ht,
		MipLevels: uint32(len(levels)),
		Format:    format,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  opts.Retained,
	}
	var arrayLayers uint32
	if opts.Array {
		arrayLayers = uint32(layers)
		desc.Dimension, desc.Layers = gpu.Dim2DArray, arrayLayers
	}
	tex, err := dev.CreateTexture(cx, desc)
	if err != nil {
		return nil, err
	}
	for lvl, l := range levels {
		bytesPerRow := uint32(l.Width) * 4
		if format.IsCompressed() {
			bw, _ := format.BlockSize()
			bytesPerRow = (uint32(l.Width) + bw - 1) / bw * format.BytesPerBlock()
		}
		n := len(l.Data) / layers
		for layer := range layers {
			dev.WriteTextureMip(tex, uint32(lvl), uint32(layer), l.Data[layer*n:(layer+1)*n], bytesPerRow)
		}
	}
	gt := &GPUTexture{tex: tex, width: w, height: ht, mipLevels: uint32(len(levels)), layers: max(arrayLayers, 1), format: format}
	gt.trackID = trackGPUResource(cx, GPUResource{
		Label:  label,
		Kind:   GPUResourceTexture,
		Bytes:  gt.ByteSize(),
		Format: format.String(),
		Owner:  "texture",
	})
	return gt, nil
}

// KTX2Sampler returns base with its filters set from the [KTX2FilterKey] of the KTX2 file in data: "nearest" sets the min, mag and mipmap filters to [gpu.FilterNearest] and turns anisotropic filtering off, which keeps pixel art sharp, and "linear" sets them to [gpu.FilterLinear]. A file without the key returns base unchanged. A file whose key/value data cannot be read, or whose filter is neither, returns an error wrapping [ErrInvalidTexture].
func KTX2Sampler(data []byte, base SamplerOptions) (SamplerOptions, error) {
	h, _, err := ktx2.DecodeHeader(data)
	if err != nil {
		return SamplerOptions{}, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
	}
	if h.KVDByteLength == 0 {
		return base, nil
	}
	end := uint64(h.KVDByteOffset) + uint64(h.KVDByteLength)
	if end > uint64(len(data)) {
		return SamplerOptions{}, fmt.Errorf("%w: KTX2 key/value data out of bounds", ErrInvalidTexture)
	}
	kvd, err := ktx2.DecodeKVD(data[h.KVDByteOffset:end])
	if err != nil {
		return SamplerOptions{}, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
	}
	v, ok := kvd[KTX2FilterKey]
	if !ok {
		return base, nil
	}
	switch string(v) {
	case "nearest":
		base.MinFilter, base.MagFilter, base.MipmapFilter = gpu.FilterNearest, gpu.FilterNearest, gpu.FilterNearest
		base.MaxAnisotropy = 0
	case "linear":
		base.MinFilter, base.MagFilter, base.MipmapFilter = gpu.FilterLinear, gpu.FilterLinear, gpu.FilterLinear
	default:
		return SamplerOptions{}, fmt.Errorf("%w: KTX2 %s %q must be linear or nearest", ErrInvalidTexture, KTX2FilterKey, v)
	}
	return base, nil
}

// decodeKTX2Texture decodes data as a 2D KTX2 texture or texture array LoadKTX2 and StartLoadKTX2 can upload with opts, refusing a texture array opts does not upload as one and a linear float (RGBA16F or RGBA32F) file: no 2D texture path uploads float levels, and decoding them to RGBA8 would clamp their range and, under a forced sRGB color space, darken them.
func decodeKTX2Texture(data []byte, opts KTX2Upload) (*ktx2.Texture, error) {
	t, err := ktx2.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
	}
	if t.LayerCount() > 1 && !opts.Array {
		return nil, fmt.Errorf("%w: KTX2 texture array of %d layers needs KTX2Upload.Array and a texture_2d_array binding", ErrInvalidTexture, t.LayerCount())
	}
	if t.Format.IsFloat() {
		return nil, fmt.Errorf("%w: KTX2 float format %s is not a 2D texture format", ErrInvalidTexture, t.Format)
	}
	return t, nil
}

// ktx2Target returns the format t's levels are transcoded to and the GPU format they upload as on dev. A block format dev supports uploads as it is, any other block format decodes to RGBA8, and UASTC or BasisLZ/ETC1S transcodes to the first of ktx2UniversalTargets dev supports.
func ktx2Target(dev *gpu.Device, t *ktx2.Texture, srgb, forceRGBA8 bool) (ktx2.Format, gpu.TextureFormat) {
	rgba := gpu.FormatRGBA8Unorm
	if srgb {
		rgba = gpu.FormatRGBA8UnormSRGB
	}
	if forceRGBA8 {
		return ktx2.FormatRGBA8, rgba
	}
	if f, ok := ktx2GPUFormat(t.Format, srgb); ok && (!f.IsCompressed() || dev.SupportsCompressedFormat(f)) {
		return t.Format, f
	}
	if (t.Format == ktx2.FormatUASTC || t.Format == ktx2.FormatETC1S) && t.Width%4 == 0 && t.Height%4 == 0 {
		for _, c := range ktx2UniversalTargets {
			if c.srgb == srgb && (c.alpha || !t.HasAlpha) && dev.SupportsCompressedFormat(c.gpu) {
				return c.format, c.gpu
			}
		}
	}
	return ktx2.FormatRGBA8, rgba
}

// ktx2UniversalTargets are the block formats a UASTC or BasisLZ/ETC1S texture transcodes to, best first; a format without alpha is skipped for a texture with alpha.
var ktx2UniversalTargets = []struct {
	format ktx2.Format
	gpu    gpu.TextureFormat
	srgb   bool
	alpha  bool
}{
	{ktx2.FormatBC7, gpu.FormatBC7RGBAUnormSRGB, true, true},
	{ktx2.FormatBC1, gpu.FormatBC1RGBAUnormSRGB, true, false},
	{ktx2.FormatBC3, gpu.FormatBC3RGBAUnormSRGB, true, true},
	{ktx2.FormatETC2, gpu.FormatETC2RGB8UnormSRGB, true, false},
	{ktx2.FormatETC2RGBA, gpu.FormatETC2RGBA8UnormSRGB, true, true},
	{ktx2.FormatASTC4x4, gpu.FormatASTC4x4UnormSRGB, true, true},
	{ktx2.FormatBC7, gpu.FormatBC7RGBAUnorm, false, true},
	{ktx2.FormatBC1, gpu.FormatBC1RGBAUnorm, false, false},
	{ktx2.FormatBC3, gpu.FormatBC3RGBAUnorm, false, true},
	{ktx2.FormatETC2, gpu.FormatETC2RGB8Unorm, false, false},
	{ktx2.FormatETC2RGBA, gpu.FormatETC2RGBA8Unorm, false, true},
	{ktx2.FormatASTC4x4, gpu.FormatASTC4x4Unorm, false, true},
}

// ktx2GPUFormat returns the GPU format a KTX2 format uploads as without decoding, and false when NSGo has none, as for UASTC.
func ktx2GPUFormat(f ktx2.Format, srgb bool) (gpu.TextureFormat, bool) {
	switch {
	case f == ktx2.FormatRGBA8 && srgb:
		return gpu.FormatRGBA8UnormSRGB, true
	case f == ktx2.FormatRGBA8:
		return gpu.FormatRGBA8Unorm, true
	case f == ktx2.FormatBC1 && srgb:
		return gpu.FormatBC1RGBAUnormSRGB, true
	case f == ktx2.FormatBC1:
		return gpu.FormatBC1RGBAUnorm, true
	case f == ktx2.FormatBC3 && srgb:
		return gpu.FormatBC3RGBAUnormSRGB, true
	case f == ktx2.FormatBC3:
		return gpu.FormatBC3RGBAUnorm, true
	case f == ktx2.FormatBC7 && srgb:
		return gpu.FormatBC7RGBAUnormSRGB, true
	case f == ktx2.FormatBC7:
		return gpu.FormatBC7RGBAUnorm, true
	case f == ktx2.FormatETC2 && srgb:
		return gpu.FormatETC2RGB8UnormSRGB, true
	case f == ktx2.FormatETC2:
		return gpu.FormatETC2RGB8Unorm, true
	case f == ktx2.FormatETC2RGBA && srgb:
		return gpu.FormatETC2RGBA8UnormSRGB, true
	case f == ktx2.FormatETC2RGBA:
		return gpu.FormatETC2RGBA8Unorm, true
	case f == ktx2.FormatASTC4x4 && srgb:
		return gpu.FormatASTC4x4UnormSRGB, true
	case f == ktx2.FormatASTC4x4:
		return gpu.FormatASTC4x4Unorm, true
	}
	return gpu.FormatUndefined, false
}
