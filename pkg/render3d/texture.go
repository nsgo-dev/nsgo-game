package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidTexture is wrapped by every error [PixelBuffer.Validate], [PixelBufferFromImage], [PixelBufferFromImageRGBA8], [UploadTexture], [UploadTexturePixels], [UploadTextureMips], [WrapGPUTexture], [GPUTexture.UpdateImage], [GPUTexture.UpdatePixels], [GPUTexture.UpdateRegion], [GPUTexture.UpdateRegionPass], [GPUTexture.UpdateSubImage], [GPUTexture.UpdateSubImagePass], [GPUTexture.UpdateMip], [GPUTexture.GenerateMipmaps], [GPUTexture.GenerateMipmapsPass], and [BindTexture] return for malformed texture data or an invalid texture handle.
var ErrInvalidTexture = errors.New("render3d: invalid texture")

// ErrInvalidSampler is wrapped by every error [SamplerOptions.Validate], [NewGPUSampler] and [BindTexture] return for malformed sampler settings or an invalid sampler handle.
var ErrInvalidSampler = errors.New("render3d: invalid sampler")

var (
	srgbLUTOnce            sync.Once
	srgbToLinearLUT        [256]float64
	srgbToLinearQuarter4K  [256]float64
	srgbByteToLinearF32LUT [256]float32
	linearToSRGBThresh     [255]float64
	linearToSRGBThresh4K   [256]float64
	linearToSRGBThresh4K32 [256]float32
	linearToSRGB4K         [4097]uint8
)

func ensureSRGBLUTs() {
	srgbLUTOnce.Do(func() {
		for i := range 256 {
			s := float64(i) / 255.0
			var lin float64
			if s <= 0.04045 {
				lin = s / 12.92
			} else {
				lin = math.Pow((s+0.055)/1.055, 2.4)
			}
			srgbToLinearLUT[i] = lin
			// Multiplying by 1024 (2^10) is an exact IEEE-754 exponent shift:
			// summing 4 entries yields ((a+b+c+d)*0.25)*4096 bit-identically.
			srgbToLinearQuarter4K[i] = lin * 1024.0
			srgbByteToLinearF32LUT[i] = SRGBToLinearChannel(float32(i) / 255.0)
		}
		for k := 1; k <= 255; k++ {
			s := (float64(k) - 0.5) / 255.0
			var th float64
			if s <= 0.04045 {
				th = s / 12.92
			} else {
				th = math.Pow((s+0.055)/1.055, 2.4)
			}
			linearToSRGBThresh[k-1] = th
			linearToSRGBThresh4K[k-1] = th * 4096.0
			linearToSRGBThresh4K32[k-1] = float32(th * 4096.0)
		}
		// Sentinel so v4096 >= linearToSRGBThresh4K[255] is always false.
		linearToSRGBThresh4K[255] = math.Inf(1)
		linearToSRGBThresh4K32[255] = float32(math.Inf(1))
		// Minimum spacing between consecutive thresholds is 4096/(255*12.92) > 1.24 > 1.0,
		// so each integer bucket [b, b+1) contains at most one threshold.
		k := 0
		for b := range 4096 {
			v := float64(b)
			for k < 255 && v >= linearToSRGBThresh4K[k] {
				k++
			}
			linearToSRGB4K[b] = uint8(k)
		}
		linearToSRGB4K[4096] = 255
	})
}

const maxPooledStagingBytes = 4 << 20

const minPooledStagingBytes = 4 << 10

// mipScratchLimits defines power-of-two staging buckets up to maxPooledStagingBytes
// so level-0 RGBA8 buffers (up to 4 MiB) and mip-chain slabs (up to 2 MiB) do not
// collide and trigger reallocations in sync.Pool.
var mipScratchLimits = [...]int{
	16 << 10,
	64 << 10,
	256 << 10,
	512 << 10,
	1 << 20,
	2 << 20,
	maxPooledStagingBytes,
}

var mipScratchPools [len(mipScratchLimits)]sync.Pool

func mipScratchBucket(n int) int {
	for i, lim := range mipScratchLimits {
		if n <= lim {
			return i
		}
	}
	return -1
}

func getMipScratch(need int) (*[]byte, []byte) {
	if need < minPooledStagingBytes || need > maxPooledStagingBytes {
		return nil, make([]byte, need)
	}
	b := mipScratchBucket(need)
	if v := mipScratchPools[b].Get(); v != nil {
		bp := v.(*[]byte)
		buf := *bp
		if cap(buf) >= need {
			buf = buf[:need]
			*bp = buf
			return bp, buf
		}
	}
	buf := make([]byte, need, mipScratchLimits[b])
	bp := new([]byte)
	*bp = buf
	return bp, buf
}

func putMipScratch(bp *[]byte) {
	if bp == nil {
		return
	}
	c := cap(*bp)
	if c < minPooledStagingBytes || c > maxPooledStagingBytes {
		return
	}
	b := mipScratchBucket(c)
	if b < 0 || c != mipScratchLimits[b] {
		return
	}
	*bp = (*bp)[:0]
	mipScratchPools[b].Put(bp)
}

var (
	// yCbCrYTab[y] = int32(y)*0x10101 + 0x01000000 offsets the fixed-point Y term
	// by +256<<16 so (yy + chroma) is always non-negative and (uint32(v) >> 16)
	// indexes yCbCrClampTab directly without branches.
	yCbCrYTab = func() (t [256]int32) {
		for i := range 256 {
			t[i] = int32(i)*0x10101 + 0x01000000
		}
		return t
	}()

	// yCbCrClampTab maps shifted fixed-point values in [0, 1023] (representing
	// [-256, 767] after the +256 bias in yCbCrYTab) to clamped bytes [0, 255].
	yCbCrClampTab = func() (t [1024]byte) {
		for i := 256; i < 512; i++ {
			t[i] = byte(i - 256)
		}
		for i := 512; i < 1024; i++ {
			t[i] = 255
		}
		return t
	}()

	// rgbaUnpremulMul[a] = ceil((0xffff << 16) / a) for 1 <= a <= 254, so
	// uint8((uint64(c) * uint64(rgbaUnpremulMul[a])) >> 24) is bit-identical to
	// uint8((uint32(c) * 0xffff / uint32(a)) >> 8) for all 0 <= c < a <= 254.
	rgbaUnpremulMul = func() (t [256]uint32) {
		for a := uint64(1); a < 255; a++ {
			t[a] = uint32(((uint64(0xffff) << 16) + a - 1) / a)
		}
		return t
	}()
)

// PixelBuffer holds uncompressed 2D pixel data on the CPU, ready to upload to a GPU view with [UploadTexturePixels].
//
// Width and Height must be positive. Format is one of [gpu.FormatRGBA8Unorm], [gpu.FormatRGBA8UnormSRGB], [gpu.FormatRG8Unorm], [gpu.FormatR8Unorm], or [gpu.FormatUndefined] (which selects RGBA8 linear or sRGB per [TextureUpload.SRGB]), or, for data textures with more than 8 bits per channel, one of the little-endian float formats [gpu.FormatRGBA16Float], [gpu.FormatR32Float] and [gpu.FormatRGBA32Float]. Float values may be negative or above 1; a device without the format stores them as RGBA16Float, or RGBA8 where it lacks that too (see [GPUTexture.RequestedFormat]). Stride is the byte distance between consecutive rows; when zero, rows are assumed tightly packed (Width * BytesPerPixel).
type PixelBuffer struct {
	Width  int
	Height int
	Stride int
	Format gpu.TextureFormat
	Pixels []byte
}

// BytesPerPixel returns the byte width of one pixel for b.Format, or zero for an unsupported format. [gpu.FormatUndefined] defaults to 4 (RGBA8).
func (b PixelBuffer) BytesPerPixel() int {
	return pixelBytesPerPixel(b.Format)
}

func pixelBytesPerPixel(format gpu.TextureFormat) int {
	switch format {
	case gpu.FormatUndefined, gpu.FormatRGBA8Unorm, gpu.FormatRGBA8UnormSRGB:
		return 4
	case gpu.FormatRG8Unorm:
		return 2
	case gpu.FormatR8Unorm:
		return 1
	case gpu.FormatRGBA16Float:
		return 8
	case gpu.FormatR32Float:
		return 4
	case gpu.FormatRGBA32Float:
		return 16
	default:
		return 0
	}
}

// TightSize returns the byte length of tightly packed rows for b (Width * Height * BytesPerPixel), or zero when b has non-positive dimensions or an unsupported format.
func (b PixelBuffer) TightSize() int {
	bpp := b.BytesPerPixel()
	if b.Width <= 0 || b.Height <= 0 || bpp == 0 {
		return 0
	}
	return b.Width * b.Height * bpp
}

// Validate reports whether b describes a valid uncompressed 2D pixel buffer: positive dimensions within uint32 range, a supported format, a non-negative stride at least one row wide, and enough bytes in Pixels for every row. Every error wraps [ErrInvalidTexture].
func (b PixelBuffer) Validate() error {
	if b.Width <= 0 || b.Height <= 0 {
		return fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidTexture, b.Width, b.Height)
	}
	if uint64(b.Width) > math.MaxUint32 || uint64(b.Height) > math.MaxUint32 {
		return fmt.Errorf("%w: dimensions %dx%d exceed uint32 range", ErrInvalidTexture, b.Width, b.Height)
	}
	bpp := b.BytesPerPixel()
	if bpp == 0 {
		return fmt.Errorf("%w: unsupported pixel format %s", ErrInvalidTexture, b.Format)
	}
	rowBytes := uint64(b.Width) * uint64(bpp)
	if rowBytes > math.MaxUint32 {
		return fmt.Errorf("%w: row width %d exceeds uint32 range", ErrInvalidTexture, rowBytes)
	}
	stride := rowBytes
	if b.Stride < 0 {
		return fmt.Errorf("%w: negative stride %d", ErrInvalidTexture, b.Stride)
	}
	if b.Stride > 0 {
		if uint64(b.Stride) > math.MaxUint32 {
			return fmt.Errorf("%w: stride %d exceeds uint32 range", ErrInvalidTexture, b.Stride)
		}
		if uint64(b.Stride) < rowBytes {
			return fmt.Errorf("%w: stride %d is smaller than row width %d", ErrInvalidTexture, b.Stride, rowBytes)
		}
		stride = uint64(b.Stride)
	}
	// Overflow-safe check for (Height-1)*stride + rowBytes <= len(Pixels).
	avail := uint64(len(b.Pixels))
	if avail < rowBytes {
		return fmt.Errorf("%w: pixel buffer has %d bytes, need at least %d", ErrInvalidTexture, len(b.Pixels), rowBytes)
	}
	if b.Height > 1 {
		rem := avail - rowBytes
		if uint64(b.Height-1) > rem/stride {
			need := uint64(b.Height-1)*stride + rowBytes
			return fmt.Errorf("%w: pixel buffer has %d bytes, need %d for %dx%d stride %d", ErrInvalidTexture, len(b.Pixels), need, b.Width, b.Height, stride)
		}
	}
	return nil
}

// PixelBufferFromImage converts any [image.Image] (including sub-images with a non-zero Bounds().Min) into a tightly packed straight-alpha [PixelBuffer] that keeps the image's precision. A 16-bit image becomes [gpu.FormatRGBA32Float] ([*image.NRGBA64], and [*image.RGBA64] divided by its alpha) or [gpu.FormatR32Float] ([*image.Gray16]) holding each 16-bit value v as v/65535, and a [*FloatImage] becomes RGBA32Float unchanged; every other image becomes RGBA8 as [PixelBufferFromImageRGBA8] converts it. Every error wraps [ErrInvalidTexture].
func PixelBufferFromImage(img image.Image) (PixelBuffer, error) {
	img, owned, err := unpackedOwned(img)
	if err != nil {
		return PixelBuffer{}, err
	}
	bounds, err := imageUploadBounds(img)
	if err != nil {
		return PixelBuffer{}, err
	}
	if buf, ok := highPrecisionPixelBuffer(img, bounds); ok {
		return buf, nil
	}
	return pixelBufferRGBA8Into(nil, img, bounds, owned), nil
}

// PixelBufferFromImageRGBA8 converts any [image.Image] (including sub-images with a non-zero Bounds().Min) into a tightly packed straight-alpha RGBA8 [PixelBuffer], rounding 16-bit and float images to 8 bits per channel. When img is already an [*image.NRGBA], its channel bytes are copied verbatim even for pixels with zero alpha, preserving packed data maps. Every error wraps [ErrInvalidTexture].
func PixelBufferFromImageRGBA8(img image.Image) (PixelBuffer, error) {
	return PixelBufferFromImageRGBA8Into(nil, img)
}

// PixelBufferFromImageRGBA8Into is [PixelBufferFromImageRGBA8] that writes into
// dst when dst is at least w*h*4 bytes and img cannot be reused zero-copy,
// allowing callers (such as downscaling pipelines) to reuse pooled staging
// buffers without allocating transient full-resolution copies.
func PixelBufferFromImageRGBA8Into(dst []byte, img image.Image) (PixelBuffer, error) {
	img, owned, err := unpackedOwned(img)
	if err != nil {
		return PixelBuffer{}, err
	}
	bounds, err := imageUploadBounds(img)
	if err != nil {
		return PixelBuffer{}, err
	}
	return pixelBufferRGBA8Into(dst, img, bounds, owned), nil
}

// imageUploadBounds returns img's bounds, or an error wrapping [ErrInvalidTexture] when img is nil, empty, or wider or taller than uint32 range.
func imageUploadBounds(img image.Image) (image.Rectangle, error) {
	if img == nil {
		return image.Rectangle{}, fmt.Errorf("%w: nil image", ErrInvalidTexture)
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return image.Rectangle{}, fmt.Errorf("%w: empty image bounds %v", ErrInvalidTexture, bounds)
	}
	if uint64(w) > math.MaxUint32 || uint64(h) > math.MaxUint32 {
		return image.Rectangle{}, fmt.Errorf("%w: image dimensions %dx%d exceed uint32 range", ErrInvalidTexture, w, h)
	}
	return bounds, nil
}

// rgbaRowOpaque reports whether every pixel in row (whose length is a multiple of 4) has alpha == 0xff.
func rgbaRowOpaque(row []byte) bool {
	n := len(row)
	i := 0
	for ; i+16 <= n; i += 16 {
		if row[i+3]&row[i+7]&row[i+11]&row[i+15] != 0xff {
			return false
		}
	}
	for ; i < n; i += 4 {
		if row[i+3] != 0xff {
			return false
		}
	}
	return true
}

// unpremulRGBARow converts premultiplied RGBA bytes in sRow into straight RGBA8 in dRow.
// sRow and dRow must have identical lengths (multiples of 4) and may alias identically.
func unpremulRGBARow(dRow, sRow []byte) {
	mul := &rgbaUnpremulMul
	n := len(sRow)
	if n == 0 {
		return
	}
	_ = sRow[n-1]
	_ = dRow[n-1]
	for i := 0; i < n; i += 4 {
		sa := sRow[i+3]
		switch sa {
		case 0xff:
			dRow[i+0] = sRow[i+0]
			dRow[i+1] = sRow[i+1]
			dRow[i+2] = sRow[i+2]
			dRow[i+3] = 0xff
		case 0:
			binary.LittleEndian.PutUint32(dRow[i:], 0)
		default:
			m := uint64(mul[sa])
			sr := sRow[i+0]
			sg := sRow[i+1]
			sb := sRow[i+2]
			var r, g, b byte
			if sr >= sa {
				r = 255
			} else {
				r = byte((uint64(sr) * m) >> 24)
			}
			if sg >= sa {
				g = 255
			} else {
				g = byte((uint64(sg) * m) >> 24)
			}
			if sb >= sa {
				b = 255
			} else {
				b = byte((uint64(sb) * m) >> 24)
			}
			binary.LittleEndian.PutUint32(dRow[i:], uint32(r)|uint32(g)<<8|uint32(b)<<16|uint32(sa)<<24)
		}
	}
}

// unpremulRGBARowInPlace converts premultiplied RGBA bytes in row to straight RGBA8 in place,
// leaving opaque (alpha == 0xff) pixels untouched.
func unpremulRGBARowInPlace(row []byte) {
	if rgbaRowOpaque(row) {
		return
	}
	mul := &rgbaUnpremulMul
	n := len(row)
	_ = row[n-1]
	for i := 0; i < n; i += 4 {
		sa := row[i+3]
		if sa == 0xff {
			continue
		}
		if sa == 0 {
			binary.LittleEndian.PutUint32(row[i:], 0)
			continue
		}
		m := uint64(mul[sa])
		sr := row[i+0]
		sg := row[i+1]
		sb := row[i+2]
		var r, g, b byte
		if sr >= sa {
			r = 255
		} else {
			r = byte((uint64(sr) * m) >> 24)
		}
		if sg >= sa {
			g = 255
		} else {
			g = byte((uint64(sg) * m) >> 24)
		}
		if sb >= sa {
			b = 255
		} else {
			b = byte((uint64(sb) * m) >> 24)
		}
		binary.LittleEndian.PutUint32(row[i:], uint32(r)|uint32(g)<<8|uint32(b)<<16|uint32(sa)<<24)
	}
}

func pixelBufferRGBA8(img image.Image, bounds image.Rectangle) PixelBuffer {
	return pixelBufferRGBA8Into(nil, img, bounds, false)
}

// pixelBufferRGBA8Into converts img[bounds] into a tightly packed straight-alpha RGBA8 PixelBuffer.
// When owned is true (e.g. a freshly decoded EncodedImage) and img is tightly packed *image.NRGBA
// or *image.RGBA, its Pix slice is reused directly (converting *image.RGBA in place) without
// allocating. Otherwise dst (when at least w*h*4 bytes) is written into instead of allocating.
func pixelBufferRGBA8Into(dst []byte, img image.Image, bounds image.Rectangle, owned bool) PixelBuffer {
	w, h := bounds.Dx(), bounds.Dy()
	rowBytes := w * 4
	total := rowBytes * h

	if owned {
		switch src := img.(type) {
		case *image.NRGBA:
			if src.Stride == rowBytes && bounds.Min == src.Rect.Min && len(src.Pix) >= total {
				return PixelBuffer{
					Width:  w,
					Height: h,
					Stride: rowBytes,
					Format: gpu.FormatRGBA8Unorm,
					Pixels: src.Pix[:total],
				}
			}
		case *image.RGBA:
			if src.Stride == rowBytes && bounds.Min == src.Rect.Min && len(src.Pix) >= total {
				pix := src.Pix[:total]
				unpremulRGBARowInPlace(pix)
				return PixelBuffer{
					Width:  w,
					Height: h,
					Stride: rowBytes,
					Format: gpu.FormatRGBA8Unorm,
					Pixels: pix,
				}
			}
		}
	}

	var pix []byte
	if len(dst) >= total {
		pix = dst[:total]
	} else {
		pix = make([]byte, total)
	}

	switch src := img.(type) {
	case *image.NRGBA:
		if src.Stride == rowBytes && bounds.Min == src.Rect.Min {
			copy(pix, src.Pix[:total])
		} else {
			for y := range h {
				off := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
				copy(pix[y*rowBytes:(y+1)*rowBytes], src.Pix[off:off+rowBytes])
			}
		}
	case *image.RGBA:
		if src.Stride == rowBytes && bounds.Min == src.Rect.Min && rgbaRowOpaque(src.Pix[:total]) {
			copy(pix, src.Pix[:total])
		} else {
			for y := range h {
				sOff := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
				dOff := y * rowBytes
				sRow := src.Pix[sOff : sOff+rowBytes : sOff+rowBytes]
				dRow := pix[dOff : dOff+rowBytes : dOff+rowBytes]
				if rgbaRowOpaque(sRow) {
					copy(dRow, sRow)
				} else {
					unpremulRGBARow(dRow, sRow)
				}
			}
		}
	case *image.YCbCr:
		convertYCbCrToRGBA8(pix, src, bounds)
	case *image.NYCbCrA:
		convertNYCbCrAToRGBA8(pix, src, bounds)
	case *image.Gray:
		for y := range h {
			sOff := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			sRow := src.Pix[sOff : sOff+w : sOff+w]
			dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
			x := 0
			for ; x+2 <= w; x += 2 {
				p0 := uint64(uint32(sRow[x])*0x00010101 | 0xff000000)
				p1 := uint64(uint32(sRow[x+1])*0x00010101 | 0xff000000)
				binary.LittleEndian.PutUint64(dRow[x*4:], p0|(p1<<32))
			}
			if x < w {
				binary.LittleEndian.PutUint32(dRow[x*4:], uint32(sRow[x])*0x00010101|0xff000000)
			}
		}
	case *image.Gray16:
		for y := range h {
			sOff := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			sRow := src.Pix[sOff : sOff+w*2 : sOff+w*2]
			dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
			x := 0
			for ; x+2 <= w; x += 2 {
				p0 := uint64(uint32(sRow[x*2])*0x00010101 | 0xff000000)
				p1 := uint64(uint32(sRow[x*2+2])*0x00010101 | 0xff000000)
				binary.LittleEndian.PutUint64(dRow[x*4:], p0|(p1<<32))
			}
			if x < w {
				binary.LittleEndian.PutUint32(dRow[x*4:], uint32(sRow[x*2])*0x00010101|0xff000000)
			}
		}
	case *image.Paletted:
		var pal [256]uint32
		limit := min(len(src.Palette), 256)
		for i := range limit {
			r, g, b, a := src.Palette[i].RGBA()
			switch a {
			case 0xffff:
				pal[i] = (r >> 8) | (g>>8)<<8 | (b>>8)<<16 | 0xff000000
			case 0:
			default:
				pr := ((r * 0xffff) / a) >> 8
				pg := ((g * 0xffff) / a) >> 8
				pb := ((b * 0xffff) / a) >> 8
				pal[i] = pr | pg<<8 | pb<<16 | (a>>8)<<24
			}
		}
		for y := range h {
			sOff := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			sRow := src.Pix[sOff : sOff+w : sOff+w]
			dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
			x := 0
			for ; x+2 <= w; x += 2 {
				binary.LittleEndian.PutUint64(dRow[x*4:], uint64(pal[sRow[x]])|uint64(pal[sRow[x+1]])<<32)
			}
			if x < w {
				binary.LittleEndian.PutUint32(dRow[x*4:], pal[sRow[x]])
			}
		}
	case *image.NRGBA64:
		for y := range h {
			sOff := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			sRow := src.Pix[sOff : sOff+w*8 : sOff+w*8]
			dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
			s := sRow
			d := dRow
			for range w {
				_ = s[7]
				_ = d[3]
				a := uint32(s[6])<<8 | uint32(s[7])
				switch a {
				case 0xffff:
					binary.LittleEndian.PutUint32(d, uint32(s[0])|uint32(s[2])<<8|uint32(s[4])<<16|0xff000000)
				case 0:
					binary.LittleEndian.PutUint32(d, 0)
				default:
					// Match draw.Draw -> color.NRGBA64.RGBA() -> color.NRGBAModel.Convert().
					r16 := (uint32(s[0])<<8 | uint32(s[1])) * a / 0xffff
					g16 := (uint32(s[2])<<8 | uint32(s[3])) * a / 0xffff
					b16 := (uint32(s[4])<<8 | uint32(s[5])) * a / 0xffff
					r := ((r16 * 0xffff) / a) >> 8
					g := ((g16 * 0xffff) / a) >> 8
					b := ((b16 * 0xffff) / a) >> 8
					binary.LittleEndian.PutUint32(d, r|g<<8|b<<16|(a>>8)<<24)
				}
				s = s[8:]
				d = d[4:]
			}
		}
	case *image.RGBA64:
		for y := range h {
			sOff := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			sRow := src.Pix[sOff : sOff+w*8 : sOff+w*8]
			dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
			s := sRow
			d := dRow
			for range w {
				_ = s[7]
				_ = d[3]
				a := uint32(s[6])<<8 | uint32(s[7])
				switch a {
				case 0xffff:
					binary.LittleEndian.PutUint32(d, uint32(s[0])|uint32(s[2])<<8|uint32(s[4])<<16|0xff000000)
				case 0:
					binary.LittleEndian.PutUint32(d, 0)
				default:
					r16 := uint32(s[0])<<8 | uint32(s[1])
					g16 := uint32(s[2])<<8 | uint32(s[3])
					b16 := uint32(s[4])<<8 | uint32(s[5])
					var r, g, b uint32
					if r16 >= a {
						r = 255
					} else {
						r = ((r16 * 0xffff) / a) >> 8
					}
					if g16 >= a {
						g = 255
					} else {
						g = ((g16 * 0xffff) / a) >> 8
					}
					if b16 >= a {
						b = 255
					} else {
						b = ((b16 * 0xffff) / a) >> 8
					}
					binary.LittleEndian.PutUint32(d, r|g<<8|b<<16|(a>>8)<<24)
				}
				s = s[8:]
				d = d[4:]
			}
		}
	case *FloatImage:
		for y := range h {
			sOff := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			sRow := src.Pix[sOff : sOff+w*4 : sOff+w*4]
			dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
			s := sRow
			d := dRow
			for range w {
				_ = s[3]
				_ = d[3]
				a := uint32(unitToUint16(s[3]))
				switch a {
				case 0xffff:
					r := uint32(unitToUint16(s[0]) >> 8)
					g := uint32(unitToUint16(s[1]) >> 8)
					b := uint32(unitToUint16(s[2]) >> 8)
					binary.LittleEndian.PutUint32(d, r|g<<8|b<<16|0xff000000)
				case 0:
					binary.LittleEndian.PutUint32(d, 0)
				default:
					r16 := uint32(unitToUint16(s[0])) * a / 0xffff
					g16 := uint32(unitToUint16(s[1])) * a / 0xffff
					b16 := uint32(unitToUint16(s[2])) * a / 0xffff
					r := ((r16 * 0xffff) / a) >> 8
					g := ((g16 * 0xffff) / a) >> 8
					b := ((b16 * 0xffff) / a) >> 8
					binary.LittleEndian.PutUint32(d, r|g<<8|b<<16|(a>>8)<<24)
				}
				s = s[4:]
				d = d[4:]
			}
		}
	default:
		dstImg := &image.NRGBA{
			Pix:    pix,
			Stride: rowBytes,
			Rect:   image.Rect(0, 0, w, h),
		}
		draw.Draw(dstImg, dstImg.Rect, img, bounds.Min, draw.Src)
	}
	return PixelBuffer{
		Width:  w,
		Height: h,
		Stride: rowBytes,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: pix,
	}
}

// writeYCbCrPixel converts a single (y, cb, cr) sample using the exact integer
// arithmetic of color.YCbCrToRGB and writes (R, G, B, a) into dst[0:4].
func writeYCbCrPixel(dst []byte, yv, cb, cr, a byte) {
	yy := yCbCrYTab[yv]
	cb1 := int32(cb) - 128
	cr1 := int32(cr) - 128
	r := yCbCrClampTab[uint32(yy+91881*cr1)>>16&1023]
	g := yCbCrClampTab[uint32(yy-22554*cb1-46802*cr1)>>16&1023]
	b := yCbCrClampTab[uint32(yy+116130*cb1)>>16&1023]
	binary.LittleEndian.PutUint32(dst, uint32(r)|uint32(g)<<8|uint32(b)<<16|uint32(a)<<24)
}

// convertYCbCrRow2x1 converts one row of horizontally 2:1 subsampled (4:2:0 or 4:2:2)
// YCbCr pixels into tightly packed opaque RGBA8.
func convertYCbCrRow2x1(dRow, yRow, cbPlane, crPlane []byte, ci, w, oddStart int) {
	yTab := &yCbCrYTab
	clamp := &yCbCrClampTab
	x := 0
	if oddStart != 0 {
		writeYCbCrPixel(dRow[0:4], yRow[0], cbPlane[ci], crPlane[ci], 0xff)
		x = 1
		ci++
	}
	pairs := (w - x) >> 1
	if pairs > 0 {
		cbRow := cbPlane[ci : ci+pairs : ci+pairs]
		crRow := crPlane[ci : ci+pairs : ci+pairs]
		ys := yRow[x : x+pairs*2]
		ds := dRow[x*4 : (x+pairs*2)*4]
		for p, cb := range cbRow {
			cb1 := int32(cb) - 128
			cr1 := int32(crRow[p]) - 128
			crR := 91881 * cr1
			cbCrG := -22554*cb1 - 46802*cr1
			cbB := 116130 * cb1

			_ = ys[1]
			yy0 := yTab[ys[0]]
			p0 := uint64(clamp[uint32(yy0+crR)>>16&1023]) |
				uint64(clamp[uint32(yy0+cbCrG)>>16&1023])<<8 |
				uint64(clamp[uint32(yy0+cbB)>>16&1023])<<16 |
				0xff000000

			yy1 := yTab[ys[1]]
			p1 := uint64(clamp[uint32(yy1+crR)>>16&1023]) |
				uint64(clamp[uint32(yy1+cbCrG)>>16&1023])<<8 |
				uint64(clamp[uint32(yy1+cbB)>>16&1023])<<16 |
				0xff000000

			binary.LittleEndian.PutUint64(ds, p0|(p1<<32))
			ys = ys[2:]
			ds = ds[8:]
		}
		x += pairs * 2
		ci += pairs
	}
	if x < w {
		writeYCbCrPixel(dRow[x*4:x*4+4], yRow[x], cbPlane[ci], crPlane[ci], 0xff)
	}
}

// convertYCbCrToRGBA8 converts src[bounds] into tightly packed opaque RGBA8
// pixels, bit-identical to draw.Draw into *image.NRGBA.
func convertYCbCrToRGBA8(pix []byte, src *image.YCbCr, bounds image.Rectangle) {
	w, h := bounds.Dx(), bounds.Dy()
	rowBytes := w * 4
	minX, minY := bounds.Min.X, bounds.Min.Y

	if minX >= 0 && minY >= 0 {
		yTab := &yCbCrYTab
		clamp := &yCbCrClampTab
		switch src.SubsampleRatio {
		case image.YCbCrSubsampleRatio420:
			oddStart := minX & 1
			y := 0
			if minY&1 != 0 {
				yi := src.YOffset(minX, minY)
				ci := src.COffset(minX, minY)
				convertYCbCrRow2x1(pix[0:rowBytes:rowBytes], src.Y[yi:yi+w:yi+w], src.Cb, src.Cr, ci, w, oddStart)
				y = 1
			}
			for ; y+1 < h; y += 2 {
				yi0 := src.YOffset(minX, minY+y)
				yi1 := yi0 + src.YStride
				ci := src.COffset(minX, minY+y)
				yRow0 := src.Y[yi0 : yi0+w : yi0+w]
				yRow1 := src.Y[yi1 : yi1+w : yi1+w]
				dRow0 := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
				dRow1 := pix[(y+1)*rowBytes : (y+2)*rowBytes : (y+2)*rowBytes]

				x := 0
				if oddStart != 0 {
					cb, cr := src.Cb[ci], src.Cr[ci]
					writeYCbCrPixel(dRow0[0:4], yRow0[0], cb, cr, 0xff)
					writeYCbCrPixel(dRow1[0:4], yRow1[0], cb, cr, 0xff)
					x = 1
					ci++
				}
				pairs := (w - x) >> 1
				if pairs > 0 {
					cbRow := src.Cb[ci : ci+pairs : ci+pairs]
					crRow := src.Cr[ci : ci+pairs : ci+pairs]
					y0 := yRow0[x : x+pairs*2]
					y1 := yRow1[x : x+pairs*2]
					d0 := dRow0[x*4 : (x+pairs*2)*4]
					d1 := dRow1[x*4 : (x+pairs*2)*4]
					for p, cb := range cbRow {
						cb1 := int32(cb) - 128
						cr1 := int32(crRow[p]) - 128
						crR := 91881 * cr1
						cbCrG := -22554*cb1 - 46802*cr1
						cbB := 116130 * cb1

						_ = y0[1]
						yy00 := yTab[y0[0]]
						p00 := uint64(clamp[uint32(yy00+crR)>>16&1023]) |
							uint64(clamp[uint32(yy00+cbCrG)>>16&1023])<<8 |
							uint64(clamp[uint32(yy00+cbB)>>16&1023])<<16 |
							0xff000000
						yy01 := yTab[y0[1]]
						p01 := uint64(clamp[uint32(yy01+crR)>>16&1023]) |
							uint64(clamp[uint32(yy01+cbCrG)>>16&1023])<<8 |
							uint64(clamp[uint32(yy01+cbB)>>16&1023])<<16 |
							0xff000000
						binary.LittleEndian.PutUint64(d0, p00|(p01<<32))

						_ = y1[1]
						yy10 := yTab[y1[0]]
						p10 := uint64(clamp[uint32(yy10+crR)>>16&1023]) |
							uint64(clamp[uint32(yy10+cbCrG)>>16&1023])<<8 |
							uint64(clamp[uint32(yy10+cbB)>>16&1023])<<16 |
							0xff000000
						yy11 := yTab[y1[1]]
						p11 := uint64(clamp[uint32(yy11+crR)>>16&1023]) |
							uint64(clamp[uint32(yy11+cbCrG)>>16&1023])<<8 |
							uint64(clamp[uint32(yy11+cbB)>>16&1023])<<16 |
							0xff000000
						binary.LittleEndian.PutUint64(d1, p10|(p11<<32))

						y0 = y0[2:]
						y1 = y1[2:]
						d0 = d0[8:]
						d1 = d1[8:]
					}
					x += pairs * 2
					ci += pairs
				}
				if x < w {
					cb, cr := src.Cb[ci], src.Cr[ci]
					writeYCbCrPixel(dRow0[x*4:x*4+4], yRow0[x], cb, cr, 0xff)
					writeYCbCrPixel(dRow1[x*4:x*4+4], yRow1[x], cb, cr, 0xff)
				}
			}
			if y < h {
				yi := src.YOffset(minX, minY+y)
				ci := src.COffset(minX, minY+y)
				convertYCbCrRow2x1(pix[y*rowBytes:(y+1)*rowBytes:(y+1)*rowBytes], src.Y[yi:yi+w:yi+w], src.Cb, src.Cr, ci, w, oddStart)
			}
			return
		case image.YCbCrSubsampleRatio422:
			oddStart := minX & 1
			for y := range h {
				yi := src.YOffset(minX, minY+y)
				ci := src.COffset(minX, minY+y)
				convertYCbCrRow2x1(pix[y*rowBytes:(y+1)*rowBytes:(y+1)*rowBytes], src.Y[yi:yi+w:yi+w], src.Cb, src.Cr, ci, w, oddStart)
			}
			return
		case image.YCbCrSubsampleRatio440:
			y := 0
			if minY&1 != 0 {
				yi := src.YOffset(minX, minY)
				ci := src.COffset(minX, minY)
				yRow := src.Y[yi : yi+w : yi+w]
				cbRow := src.Cb[ci : ci+w : ci+w]
				crRow := src.Cr[ci : ci+w : ci+w]
				dRow := pix[0:rowBytes:rowBytes]
				for x, yv := range yRow {
					writeYCbCrPixel(dRow[x*4:x*4+4], yv, cbRow[x], crRow[x], 0xff)
				}
				y = 1
			}
			for ; y+1 < h; y += 2 {
				yi0 := src.YOffset(minX, minY+y)
				yi1 := yi0 + src.YStride
				ci := src.COffset(minX, minY+y)
				yRow0 := src.Y[yi0 : yi0+w : yi0+w]
				yRow1 := src.Y[yi1 : yi1+w : yi1+w]
				cbRow := src.Cb[ci : ci+w : ci+w]
				crRow := src.Cr[ci : ci+w : ci+w]
				d0 := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
				d1 := pix[(y+1)*rowBytes : (y+2)*rowBytes : (y+2)*rowBytes]
				for x, cb := range cbRow {
					cb1 := int32(cb) - 128
					cr1 := int32(crRow[x]) - 128
					crR := 91881 * cr1
					cbCrG := -22554*cb1 - 46802*cr1
					cbB := 116130 * cb1

					yy0 := yTab[yRow0[x]]
					binary.LittleEndian.PutUint32(d0,
						uint32(clamp[uint32(yy0+crR)>>16&1023])|
							uint32(clamp[uint32(yy0+cbCrG)>>16&1023])<<8|
							uint32(clamp[uint32(yy0+cbB)>>16&1023])<<16|
							0xff000000)

					yy1 := yTab[yRow1[x]]
					binary.LittleEndian.PutUint32(d1,
						uint32(clamp[uint32(yy1+crR)>>16&1023])|
							uint32(clamp[uint32(yy1+cbCrG)>>16&1023])<<8|
							uint32(clamp[uint32(yy1+cbB)>>16&1023])<<16|
							0xff000000)
					d0 = d0[4:]
					d1 = d1[4:]
				}
			}
			if y < h {
				yi := src.YOffset(minX, minY+y)
				ci := src.COffset(minX, minY+y)
				yRow := src.Y[yi : yi+w : yi+w]
				cbRow := src.Cb[ci : ci+w : ci+w]
				crRow := src.Cr[ci : ci+w : ci+w]
				dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
				for x, yv := range yRow {
					writeYCbCrPixel(dRow[x*4:x*4+4], yv, cbRow[x], crRow[x], 0xff)
				}
			}
			return
		case image.YCbCrSubsampleRatio444:
			for y := range h {
				yi := src.YOffset(minX, minY+y)
				ci := src.COffset(minX, minY+y)
				yRow := src.Y[yi : yi+w : yi+w]
				cbRow := src.Cb[ci : ci+w : ci+w]
				crRow := src.Cr[ci : ci+w : ci+w]
				dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
				x := 0
				for ; x+2 <= w; x += 2 {
					yy0 := yTab[yRow[x]]
					cb0 := int32(cbRow[x]) - 128
					cr0 := int32(crRow[x]) - 128
					p0 := uint64(clamp[uint32(yy0+91881*cr0)>>16&1023]) |
						uint64(clamp[uint32(yy0-22554*cb0-46802*cr0)>>16&1023])<<8 |
						uint64(clamp[uint32(yy0+116130*cb0)>>16&1023])<<16 |
						0xff000000

					yy1 := yTab[yRow[x+1]]
					cb1 := int32(cbRow[x+1]) - 128
					cr1 := int32(crRow[x+1]) - 128
					p1 := uint64(clamp[uint32(yy1+91881*cr1)>>16&1023]) |
						uint64(clamp[uint32(yy1-22554*cb1-46802*cr1)>>16&1023])<<8 |
						uint64(clamp[uint32(yy1+116130*cb1)>>16&1023])<<16 |
						0xff000000

					binary.LittleEndian.PutUint64(dRow[x*4:], p0|(p1<<32))
				}
				if x < w {
					writeYCbCrPixel(dRow[x*4:x*4+4], yRow[x], cbRow[x], crRow[x], 0xff)
				}
			}
			return
		}
	}

	// General fallback for 4:1:1, 4:1:0, or negative coordinates.
	for y := range h {
		sy := minY + y
		yi := src.YOffset(minX, sy)
		yRow := src.Y[yi : yi+w : yi+w]
		dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
		for x := range w {
			ci := src.COffset(minX+x, sy)
			writeYCbCrPixel(dRow[x*4:x*4+4], yRow[x], src.Cb[ci], src.Cr[ci], 0xff)
		}
	}
}

// writeNYCbCrAPixel writes a single NYCbCrA sample bit-identically to
// draw.Draw into *image.NRGBA (which zeroes RGB when a == 0 and routes partial
// alpha through color.NRGBAModel).
func writeNYCbCrAPixel(dst []byte, yv, cb, cr, a byte) {
	switch a {
	case 0:
		binary.LittleEndian.PutUint32(dst, 0)
	case 0xff:
		writeYCbCrPixel(dst, yv, cb, cr, 0xff)
	default:
		c := color.NRGBAModel.Convert(color.NYCbCrA{YCbCr: color.YCbCr{Y: yv, Cb: cb, Cr: cr}, A: a}).(color.NRGBA)
		binary.LittleEndian.PutUint32(dst, uint32(c.R)|uint32(c.G)<<8|uint32(c.B)<<16|uint32(c.A)<<24)
	}
}

// convertNYCbCrAToRGBA8 converts src[bounds] into tightly packed straight-alpha
// RGBA8 pixels, bit-identical to draw.Draw into *image.NRGBA.
func convertNYCbCrAToRGBA8(pix []byte, src *image.NYCbCrA, bounds image.Rectangle) {
	w, h := bounds.Dx(), bounds.Dy()
	rowBytes := w * 4
	minX, minY := bounds.Min.X, bounds.Min.Y

	if minX >= 0 && minY >= 0 {
		yTab := &yCbCrYTab
		clamp := &yCbCrClampTab
		switch src.SubsampleRatio {
		case image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio422:
			oddStart := minX & 1
			for y := range h {
				yi := src.YOffset(minX, minY+y)
				ci := src.COffset(minX, minY+y)
				ai := src.AOffset(minX, minY+y)
				yRow := src.Y[yi : yi+w : yi+w]
				aRow := src.A[ai : ai+w : ai+w]
				dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
				x := 0
				if oddStart != 0 {
					writeNYCbCrAPixel(dRow[0:4], yRow[0], src.Cb[ci], src.Cr[ci], aRow[0])
					x = 1
					ci++
				}
				pairs := (w - x) >> 1
				if pairs > 0 {
					cbRow := src.Cb[ci : ci+pairs : ci+pairs]
					crRow := src.Cr[ci : ci+pairs : ci+pairs]
					ys := yRow[x : x+pairs*2]
					as := aRow[x : x+pairs*2]
					ds := dRow[x*4 : (x+pairs*2)*4]
					for p, cb := range cbRow {
						_ = as[1]
						_ = ys[1]
						a0, a1 := as[0], as[1]
						if a0&a1 == 0xff {
							cb1 := int32(cb) - 128
							cr1 := int32(crRow[p]) - 128
							crR := 91881 * cr1
							cbCrG := -22554*cb1 - 46802*cr1
							cbB := 116130 * cb1

							yy0 := yTab[ys[0]]
							p0 := uint64(clamp[uint32(yy0+crR)>>16&1023]) |
								uint64(clamp[uint32(yy0+cbCrG)>>16&1023])<<8 |
								uint64(clamp[uint32(yy0+cbB)>>16&1023])<<16 |
								0xff000000

							yy1 := yTab[ys[1]]
							p1 := uint64(clamp[uint32(yy1+crR)>>16&1023]) |
								uint64(clamp[uint32(yy1+cbCrG)>>16&1023])<<8 |
								uint64(clamp[uint32(yy1+cbB)>>16&1023])<<16 |
								0xff000000

							binary.LittleEndian.PutUint64(ds, p0|(p1<<32))
						} else if a0|a1 == 0 {
							binary.LittleEndian.PutUint64(ds, 0)
						} else {
							cr := crRow[p]
							writeNYCbCrAPixel(ds[0:4], ys[0], cb, cr, a0)
							writeNYCbCrAPixel(ds[4:8], ys[1], cb, cr, a1)
						}
						ys = ys[2:]
						as = as[2:]
						ds = ds[8:]
					}
					x += pairs * 2
					ci += pairs
				}
				if x < w {
					writeNYCbCrAPixel(dRow[x*4:x*4+4], yRow[x], src.Cb[ci], src.Cr[ci], aRow[x])
				}
			}
			return
		case image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio440:
			for y := range h {
				yi := src.YOffset(minX, minY+y)
				ci := src.COffset(minX, minY+y)
				ai := src.AOffset(minX, minY+y)
				yRow := src.Y[yi : yi+w : yi+w]
				cbRow := src.Cb[ci : ci+w : ci+w]
				crRow := src.Cr[ci : ci+w : ci+w]
				aRow := src.A[ai : ai+w : ai+w]
				dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
				for x := range w {
					writeNYCbCrAPixel(dRow[x*4:x*4+4], yRow[x], cbRow[x], crRow[x], aRow[x])
				}
			}
			return
		}
	}

	for y := range h {
		sy := minY + y
		yi := src.YOffset(minX, sy)
		ai := src.AOffset(minX, sy)
		yRow := src.Y[yi : yi+w : yi+w]
		aRow := src.A[ai : ai+w : ai+w]
		dRow := pix[y*rowBytes : (y+1)*rowBytes : (y+1)*rowBytes]
		for x := range w {
			ci := src.COffset(minX+x, sy)
			writeNYCbCrAPixel(dRow[x*4:x*4+4], yRow[x], src.Cb[ci], src.Cr[ci], aRow[x])
		}
	}
}

// pixelBufferViewForUpload returns a read-only PixelBuffer view directly into
// src.Pix when img is *image.NRGBA, avoiding a full-image copy before upload.
func pixelBufferViewForUpload(img image.Image) (PixelBuffer, error) {
	if src, ok := img.(*image.NRGBA); ok {
		if src == nil {
			return PixelBuffer{}, fmt.Errorf("%w: nil image", ErrInvalidTexture)
		}
		bounds := src.Bounds()
		w, h := bounds.Dx(), bounds.Dy()
		if w <= 0 || h <= 0 {
			return PixelBuffer{}, fmt.Errorf("%w: empty image bounds %v", ErrInvalidTexture, bounds)
		}
		if uint64(w) > math.MaxUint32 || uint64(h) > math.MaxUint32 {
			return PixelBuffer{}, fmt.Errorf("%w: image dimensions %dx%d exceed uint32 range", ErrInvalidTexture, w, h)
		}
		off := src.PixOffset(bounds.Min.X, bounds.Min.Y)
		if off >= 0 && off <= len(src.Pix) && src.Stride >= w*4 {
			return PixelBuffer{
				Width:  w,
				Height: h,
				Stride: src.Stride,
				Format: gpu.FormatRGBA8Unorm,
				Pixels: src.Pix[off:],
			}, nil
		}
	}
	return PixelBufferFromImageRGBA8(img)
}

// TextureUpload configures [UploadTexture], [UploadTexturePixels], and [UploadTextureMips].
type TextureUpload struct {
	// Label names the texture in GPU capture tools.
	Label string
	// SRGB stores RGBA8 channels in [gpu.FormatRGBA8UnormSRGB] so the GPU decodes RGB to linear light when sampling. Set it for color textures (base color / albedo, emissive); leave it false for data textures (normal, metallic-roughness, occlusion). Only RGBA8 data can be sRGB: a float buffer, or a 16-bit image at a Precision above 8, with SRGB set is refused.
	SRGB bool
	// Precision selects how many bits per channel [UploadTexture] and [Uploader.QueueTexture] keep from 16-bit and float images; the zero value converts every image to RGBA8.
	Precision TexturePrecision
	// Mipmaps builds a CPU mipmap chain (box-filtered in linear light when SRGB is true) and uploads every level, so mipmapping works on every GPU backend including those without GPU mipmap generation.
	Mipmaps bool
	// GPUMipmaps allocates a mipmap chain (bounded by MaxMipLevels, even when Mipmaps is false) with [gpu.TextureRenderAttachment] usage and generates mip levels 1..MipLevels-1 on the GPU via [gpu.Device.GenerateMipmaps] whenever [gpu.Features].MipmapGeneration is supported. When native GPU mipmap generation is unavailable, [UploadTexturePixels] and [GPUTexture.UpdatePixels] fall back to CPU downsampling while [GPUTexture.UpdateRegion] and [GPUTexture.GenerateMipmaps] use a GPU fullscreen 2x2 downsample pass.
	GPUMipmaps bool
	// MaxMipLevels caps the mipmap chain when Mipmaps or GPUMipmaps is true; zero generates the full chain down to 1x1.
	MaxMipLevels uint32
	// AlphaCoverageCutoff, for a mipmapped RGBA8 texture that is alpha-tested at this cutoff (the base color of an [AlphaMask] material, see [MaskCoverageCutoff]), scales the alpha of every box-filtered mip level so the share of its linearly filtered alpha that reaches the cutoff matches the base level's, so thin cutout features such as leaves, fences and hair cards do not thin out and vanish with distance. RGB is unaffected. Zero, a value outside (0, 1], a texture without mipmaps or an RG8 or R8 texture keeps the plain box filter, byte for byte. [UploadTexturePixels] and [GPUTexture.UpdatePixels] build such a chain on the CPU even when GPUMipmaps is set, since GPU mipmap generation cannot rescale alpha; [GPUTexture.UpdateRegion], [GPUTexture.GenerateMipmaps] and the levels given to [UploadTextureMips] do not apply it.
	AlphaCoverageCutoff float32
	// Retained keeps a CPU copy of the texture and its uploaded mip levels so NSGo recreates them after a device loss (see [gpu.TextureDesc].Retained). When GPUMipmaps generates levels > 0 on the GPU without uploading them, only mip 0 is replayed on restore; call [GPUTexture.GenerateMipmaps] after restore or use CPU Mipmaps for automatic full-chain replay.
	Retained bool
	// Projector keeps a CPU copy of the base level (refreshed by [GPUTexture.UpdatePixels] and [GPUTexture.UpdateRegion]) so the texture can be a spot or point light cookie ([SpotLight.Projector], [PointLight.Projector], [ClusterLight.Projector]): the cookie atlas resamples it on the CPU, and [EvaluateSpotCookie] / [EvaluatePointCookie] sample it. A projector texture uploaded without it is refused by light validation, and so is a float texture uploaded with it. Leave it false for every other texture so it does not hold a second copy of its pixels.
	Projector bool
}

// GPUTexture is a 2D (or 2D array) texture on an NSGo [gpu.Device]. Textures created by [UploadTexture], [UploadTexturePixels], or [UploadTextureMips] belong to the [core.Scope] passed at upload and are released when that scope is disposed or when [GPUTexture.Close] is called. Non-owning wrappers returned by [WrapGPUTexture] detach on [GPUTexture.Close] without closing the caller's underlying [gpu.Texture]. Use it from the engine goroutine, like the [gpu.Device] it came from.
type GPUTexture struct {
	tex       *gpu.Texture
	cx        *core.Scope
	width     uint32
	height    uint32
	mipLevels uint32
	layers    uint32
	format    gpu.TextureFormat
	// requested is the format the uploaded pixels asked for, which differs from format when the device lacked it; zero means format.
	requested  gpu.TextureFormat
	label      string
	trackID    uint64
	cpuPixels  []byte
	cpuGen     uint64
	gpuMipmaps bool
	retained   bool
	nonOwning  bool
	mipGen     *mipDownsampler
	// coverageCutoff is the [TextureUpload.AlphaCoverageCutoff] its CPU mip chain is built with.
	coverageCutoff float32
}

// UploadTexture converts img to straight alpha at opts.Precision (RGBA8 unless it is above [TexturePrecision8] and img is a 16-bit image or a [*FloatImage]) and uploads it to dev, scoped to cx. An invalid image or precision returns an error wrapping [ErrInvalidTexture] before anything is created; a device error (such as [gpu.ErrDeviceLost] or dimensions over [gpu.Limits].MaxTextureDimension2D) is returned as the [gpu.Error] NSGo reports.
func UploadTexture(cx *core.Scope, dev *gpu.Device, img image.Image, opts TextureUpload) (*GPUTexture, error) {
	dec, owned, err := unpackedOwned(img)
	if err != nil {
		return nil, err
	}
	if !opts.Precision.Valid() {
		return nil, fmt.Errorf("%w: unknown texture precision %s", ErrInvalidTexture, opts.Precision)
	}
	if opts.Precision != TexturePrecision8 && highPrecisionImage(dec) {
		buf, err := imagePixelBuffer(dec, opts.Precision)
		if err != nil {
			return nil, err
		}
		return UploadTexturePixels(cx, dev, buf, opts)
	}
	bounds, err := imageUploadBounds(dec)
	if err != nil {
		return nil, err
	}
	if owned && pixelBufferCanReuseOwned(dec, bounds) {
		buf := pixelBufferRGBA8Into(nil, dec, bounds, true)
		return UploadTexturePixels(cx, dev, buf, opts)
	}
	bp, dst := getMipScratch(bounds.Dx() * bounds.Dy() * 4)
	if bp != nil {
		defer putMipScratch(bp)
	}
	buf := pixelBufferRGBA8Into(dst, dec, bounds, false)
	return UploadTexturePixels(cx, dev, buf, opts)
}

// UploadTexturePixels validates buf and uploads it to dev as a sampled 2D texture, scoped to cx. When opts.GPUMipmaps is true, opts.AlphaCoverageCutoff is unset and dev supports [gpu.Features].MipmapGeneration, only mip 0 is uploaded and levels 1..MipLevels-1 are generated via [gpu.Device.GenerateMipmaps]; otherwise, when opts.Mipmaps or opts.GPUMipmaps is true, every level of the mipmap chain is generated on the CPU (in linear light for sRGB textures, in float for float textures, with alpha coverage preserved when opts.AlphaCoverageCutoff is set) and uploaded with [gpu.Device.WriteTextureMip]. A float buffer whose format dev lacks ([gpu.Device.SupportsFormat]) is converted to [gpu.FormatRGBA16Float], or to RGBA8 on a device without that, and [GPUTexture.RequestedFormat] reports the format it asked for.
func UploadTexturePixels(cx *core.Scope, dev *gpu.Device, buf PixelBuffer, opts TextureUpload) (*GPUTexture, error) {
	if err := buf.Validate(); err != nil {
		return nil, err
	}
	requested, err := resolveTextureFormat(buf.Format, opts.SRGB)
	if err != nil {
		return nil, err
	}
	if opts.Projector && isFloatPixelFormat(requested) {
		return nil, fmt.Errorf("%w: a projector texture must be 8-bit, got %s", ErrInvalidTexture, requested)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	format := deviceTextureFormat(dev, requested)
	w, h := uint32(buf.Width), uint32(buf.Height)
	mipLevels := uint32(1)
	if opts.Mipmaps || opts.GPUMipmaps {
		mipLevels = gpu.MaxMipLevels(w, h)
		if opts.MaxMipLevels > 0 && opts.MaxMipLevels < mipLevels {
			mipLevels = opts.MaxMipLevels
		}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.texture"
	}
	usage := gpu.TextureSampled | gpu.TextureCopyDst
	if opts.GPUMipmaps && mipLevels > 1 {
		usage |= gpu.TextureRenderAttachment
	}
	tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     label,
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		MipLevels: mipLevels,
		Format:    format,
		Usage:     usage,
		Retained:  opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	gpuMips := opts.GPUMipmaps && mipLevels > 1
	if err := uploadTextureWithOptions(dev, tex, buf, format, mipLevels, gpuMips, opts.AlphaCoverageCutoff); err != nil {
		_ = tex.Close()
		return nil, err
	}
	gt := &GPUTexture{
		tex:            tex,
		cx:             cx,
		width:          w,
		height:         h,
		mipLevels:      mipLevels,
		layers:         1,
		format:         format,
		requested:      requested,
		label:          label,
		gpuMipmaps:     gpuMips,
		retained:       opts.Retained,
		coverageCutoff: opts.AlphaCoverageCutoff,
	}
	if opts.Projector {
		gt.cpuPixels = copyTightPixels(nil, buf, format)
		gt.cpuGen = 1
	}
	gt.trackID = trackGPUResource(cx, GPUResource{
		Label:  label,
		Kind:   GPUResourceTexture,
		Bytes:  gt.ByteSize(),
		Format: format.String(),
		Owner:  "texture",
	})
	return gt, nil
}

// UploadTextureMips validates a caller-supplied mipmap chain and uploads every level verbatim to dev as a sampled 2D texture scoped to cx, without overwriting levels with box-filtered mips.
//
// levels must be non-empty and contain at most [gpu.MaxMipLevels](levels[0].Width, levels[0].Height) entries, where each level i has exact dimensions [gpu.MipSize](w0, h0, i) and a pixel format consistent with level 0 and opts.SRGB. Float levels fall back as in [UploadTexturePixels] on a device without their format. opts.Mipmaps and opts.MaxMipLevels are ignored because len(levels) defines the mip count; setting opts.GPUMipmaps includes [gpu.TextureRenderAttachment] usage and enables automatic mip regeneration on subsequent [GPUTexture.UpdateRegion] and [GPUTexture.UpdatePixels] calls.
func UploadTextureMips(cx *core.Scope, dev *gpu.Device, levels []PixelBuffer, opts TextureUpload) (*GPUTexture, error) {
	if len(levels) == 0 {
		return nil, fmt.Errorf("%w: mipmap chain must contain at least one level", ErrInvalidTexture)
	}
	if err := levels[0].Validate(); err != nil {
		return nil, fmt.Errorf("mip level 0: %w", err)
	}
	format, err := resolveTextureFormat(levels[0].Format, opts.SRGB)
	if err != nil {
		return nil, err
	}
	w0, h0 := uint32(levels[0].Width), uint32(levels[0].Height)
	maxMips := gpu.MaxMipLevels(w0, h0)
	if uint64(len(levels)) > uint64(maxMips) {
		return nil, fmt.Errorf("%w: mip level count %d exceeds maximum %d for %dx%d", ErrInvalidTexture, len(levels), maxMips, w0, h0)
	}
	for i := 1; i < len(levels); i++ {
		if err := levels[i].Validate(); err != nil {
			return nil, fmt.Errorf("mip level %d: %w", i, err)
		}
		wantW, wantH := gpu.MipSize(w0, h0, uint32(i))
		if uint32(levels[i].Width) != wantW || uint32(levels[i].Height) != wantH {
			return nil, fmt.Errorf("%w: mip level %d dimensions %dx%d do not match expected %dx%d", ErrInvalidTexture, i, levels[i].Width, levels[i].Height, wantW, wantH)
		}
		lvlSRGB := opts.SRGB
		if levels[i].Format == gpu.FormatUndefined {
			lvlSRGB = format.IsSRGB()
		}
		lvlFmt, err := resolveTextureFormat(levels[i].Format, lvlSRGB)
		if err != nil {
			return nil, fmt.Errorf("mip level %d: %w", i, err)
		}
		if lvlFmt != format {
			return nil, fmt.Errorf("%w: mip level %d format %s does not match base format %s", ErrInvalidTexture, i, lvlFmt, format)
		}
	}
	if opts.Projector && isFloatPixelFormat(format) {
		return nil, fmt.Errorf("%w: a projector texture must be 8-bit, got %s", ErrInvalidTexture, format)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	requested := format
	format = deviceTextureFormat(dev, requested)
	mipLevels := uint32(len(levels))
	label := opts.Label
	if label == "" {
		label = "render3d.texture"
	}
	usage := gpu.TextureSampled | gpu.TextureCopyDst
	if opts.GPUMipmaps && mipLevels > 1 {
		usage |= gpu.TextureRenderAttachment
	}
	tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     label,
		Dimension: gpu.Dim2D,
		Width:     w0,
		Height:    h0,
		MipLevels: mipLevels,
		Format:    format,
		Usage:     usage,
		Retained:  opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	bpp := pixelBytesPerPixel(format)
	for lvl, buf := range levels {
		if isFloatPixelFormat(buf.Format) && buf.Format != format {
			buf = convertPixelBuffer(buf, format)
		}
		stride := buf.Stride
		if stride == 0 {
			stride = buf.Width * bpp
		}
		dev.WriteTextureMip(tex, uint32(lvl), 0, buf.Pixels, uint32(stride))
	}
	gt := &GPUTexture{
		tex:        tex,
		cx:         cx,
		width:      w0,
		height:     h0,
		mipLevels:  mipLevels,
		layers:     1,
		format:     format,
		requested:  requested,
		label:      label,
		gpuMipmaps: opts.GPUMipmaps && mipLevels > 1,
		retained:   opts.Retained,
	}
	if opts.Projector {
		gt.cpuPixels = copyTightPixels(nil, levels[0], format)
		gt.cpuGen = 1
	}
	gt.trackID = trackGPUResource(cx, GPUResource{
		Label:  label,
		Kind:   GPUResourceTexture,
		Bytes:  gt.ByteSize(),
		Format: format.String(),
		Owner:  "texture",
	})
	return gt, nil
}

// WrapGPUTexture wraps an existing live [*gpu.Texture]—such as a hardware-decoded video plane from [gpu.Device.ImportTexture], a compute storage texture, or an external 2D render target—in a non-owning [*GPUTexture] so it can be bound to [GPUMaterial], [CustomMaterial], and [BindTexture].
//
// Metadata (Width, Height, MipLevels, Layers, Format, and SRGB) is derived from tex.Desc(). tex must be a live, single-sampled [gpu.Dim2D] or [gpu.Dim2DArray] texture with [gpu.TextureSampled] usage. The returned wrapper does not own tex and is not recorded in [Resources]; calling [GPUTexture.Close] detaches the wrapper (making [GPUTexture.Valid] false and [GPUTexture.Texture] nil) without closing tex.
func WrapGPUTexture(tex *gpu.Texture) (*GPUTexture, error) {
	if tex == nil || !tex.Valid() {
		return nil, fmt.Errorf("%w: texture is nil or not valid", ErrInvalidTexture)
	}
	desc := tex.Desc()
	if desc.Width == 0 || desc.Height == 0 {
		return nil, fmt.Errorf("%w: texture dimensions %dx%d must be positive", ErrInvalidTexture, desc.Width, desc.Height)
	}
	if desc.Format == gpu.FormatUndefined {
		return nil, fmt.Errorf("%w: texture format is undefined", ErrInvalidTexture)
	}
	if desc.Dimension != gpu.Dim2D && desc.Dimension != gpu.Dim2DArray {
		return nil, fmt.Errorf("%w: WrapGPUTexture requires Dim2D or Dim2DArray texture, got dimension %d", ErrInvalidTexture, desc.Dimension)
	}
	if desc.SampleCount > 1 {
		return nil, fmt.Errorf("%w: WrapGPUTexture does not support multisampled textures (SampleCount=%d)", ErrInvalidTexture, desc.SampleCount)
	}
	if desc.Usage&gpu.TextureSampled == 0 {
		return nil, fmt.Errorf("%w: WrapGPUTexture requires TextureSampled usage", ErrInvalidTexture)
	}
	return &GPUTexture{
		tex:       tex,
		width:     desc.Width,
		height:    desc.Height,
		mipLevels: max(desc.MipLevels, 1),
		layers:    max(desc.Layers, 1),
		format:    desc.Format,
		label:     desc.Label,
		nonOwning: true,
	}, nil
}

// UpdateImage replaces t's pixels from img (and regenerates its mip chain when t has more than one mip level). img must have the same dimensions as t. t must have an RGBA8 format, or a float format, into which img is converted at the precision it carries ([TexturePrecision]).
func (t *GPUTexture) UpdateImage(dev *gpu.Device, img image.Image) error {
	buf, err := t.imageUpdatePixels(img)
	if err != nil {
		return err
	}
	return t.UpdatePixels(dev, buf)
}

// imageUpdatePixels converts img for an update of t: to RGBA8, or to the float format t was uploaded with at the precision img carries.
func (t *GPUTexture) imageUpdatePixels(img image.Image) (PixelBuffer, error) {
	requested := t.RequestedFormat()
	buf, err := imagePixelBuffer(img, precisionForFormat(requested))
	if err != nil {
		return PixelBuffer{}, err
	}
	if isFloatPixelFormat(requested) && buf.Format != requested {
		buf = convertPixelBuffer(buf, requested)
	}
	return buf, nil
}

// UpdatePixels replaces t's pixels from buf (and regenerates its mip chain when t has more than one mip level). buf must match t's dimensions and pixel format (passing [gpu.FormatUndefined] or [gpu.FormatRGBA8Unorm] is accepted for both linear and sRGB RGBA8 textures, and [GPUTexture.RequestedFormat] for a texture that fell back to another format).
func (t *GPUTexture) UpdatePixels(dev *gpu.Device, buf PixelBuffer) error {
	if err := validateWritable2DTexture(t); err != nil {
		return err
	}
	if err := buf.Validate(); err != nil {
		return err
	}
	if uint32(buf.Width) != t.width || uint32(buf.Height) != t.height {
		return fmt.Errorf("%w: update size %dx%d does not match texture %dx%d", ErrInvalidTexture, buf.Width, buf.Height, t.width, t.height)
	}
	if !t.acceptsUpdateFormat(buf.Format) {
		return fmt.Errorf("%w: update format %s does not match texture format %s", ErrInvalidTexture, buf.Format, t.format)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if err := uploadTextureWithOptions(dev, t.tex, buf, t.format, t.mipLevels, t.gpuMipmaps, t.coverageCutoff); err != nil {
		return err
	}
	if t.cpuPixels != nil {
		t.cpuPixels = copyTightPixels(t.cpuPixels, buf, t.format)
		t.cpuGen++
	}
	return nil
}

// UpdateRegion copies buf into the sub-rectangle (x, y, buf.Width, buf.Height) of mip level 0 of t without disturbing surrounding texels.
//
// t must be a live, writable, uncompressed 2D texture, and the rectangle must lie within t's base dimensions. When t was created with [TextureUpload.GPUMipmaps] and has more than one mip level, UpdateRegion automatically regenerates mip levels 1..MipLevels-1 via [GPUTexture.GenerateMipmaps]. On devices where [gpu.Features].MipmapGeneration is false, that shader fallback submits a standalone command buffer via dev.Submit and must not be called between BeginFrame and EndFrame (such as inside a gpu.View OnFrame callback); use [GPUTexture.UpdateRegionPass] inside OnFrame instead. For textures uploaded with CPU mipmaps or custom mip chains, UpdateRegion updates mip 0 only so callers can batch multiple sub-rect updates before calling [GPUTexture.GenerateMipmaps], [GPUTexture.GenerateMipmapsPass], or [GPUTexture.UpdateMip].
func (t *GPUTexture) UpdateRegion(dev *gpu.Device, x, y uint32, buf PixelBuffer) error {
	if err := t.writeRegionMip0(dev, x, y, buf); err != nil {
		return err
	}
	if t.gpuMipmaps && t.mipLevels > 1 {
		return t.GenerateMipmaps(dev)
	}
	return nil
}

// UpdateRegionPass copies buf into the sub-rectangle (x, y, buf.Width, buf.Height) of mip level 0 of t and, when t was created with [TextureUpload.GPUMipmaps] and has more than one mip level, regenerates mip levels 1..MipLevels-1 without submitting a standalone command buffer.
//
// When dev supports [gpu.Features].MipmapGeneration, mip regeneration uses [gpu.Device.GenerateMipmaps] (which executes after the region write and before passes in the same submission). Otherwise it records fullscreen 2x2 downsample render passes directly onto target (a [*gpu.Encoder] or [*gpu.Frame]) via [GPUTexture.GenerateMipmapsPass], making UpdateRegionPass safe to call inside live gpu.View OnFrame callbacks on every backend.
func (t *GPUTexture) UpdateRegionPass(dev *gpu.Device, target RenderPassTarget, x, y uint32, buf PixelBuffer) error {
	buf, err := validateRegionWrite(t, dev, x, y, buf)
	if err != nil {
		return err
	}
	if isNilPassTarget(target) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	t.applyRegionMip0(dev, x, y, buf)
	if t.gpuMipmaps && t.mipLevels > 1 {
		if dev.Features().MipmapGeneration {
			err := dev.GenerateMipmaps(t.tex)
			if err == nil {
				return nil
			}
			if !errors.Is(err, gpu.ErrUnsupported) {
				return err
			}
		}
		return t.GenerateMipmapsPass(dev, target)
	}
	return nil
}

// UpdateSubImage converts img to straight alpha (RGBA8, or the float format of a float texture as [GPUTexture.UpdateImage] does) and copies it into the sub-rectangle starting at (x, y) in mip level 0 of t. See [GPUTexture.UpdateRegion] for bounds, mipmap, and frame-boundary behavior; use [GPUTexture.UpdateSubImagePass] inside live gpu.View OnFrame callbacks for [TextureUpload.GPUMipmaps] textures.
func (t *GPUTexture) UpdateSubImage(dev *gpu.Device, x, y uint32, img image.Image) error {
	buf, err := t.imageUpdatePixels(img)
	if err != nil {
		return err
	}
	return t.UpdateRegion(dev, x, y, buf)
}

// UpdateSubImagePass converts img to straight alpha (RGBA8, or the float format of a float texture as [GPUTexture.UpdateImage] does) and copies it into the sub-rectangle starting at (x, y) in mip level 0 of t, recording any GPU mipmap generation onto target without calling dev.Submit. See [GPUTexture.UpdateRegionPass] for details.
func (t *GPUTexture) UpdateSubImagePass(dev *gpu.Device, target RenderPassTarget, x, y uint32, img image.Image) error {
	buf, err := t.imageUpdatePixels(img)
	if err != nil {
		return err
	}
	return t.UpdateRegionPass(dev, target, x, y, buf)
}

// validateRegionWrite checks a region write of buf at (x, y) into t and returns buf in t's storage format ([GPUTexture.storagePixels]).
func validateRegionWrite(t *GPUTexture, dev *gpu.Device, x, y uint32, buf PixelBuffer) (PixelBuffer, error) {
	if err := validateWritable2DTexture(t); err != nil {
		return PixelBuffer{}, err
	}
	if err := buf.Validate(); err != nil {
		return PixelBuffer{}, err
	}
	if uint64(x)+uint64(buf.Width) > uint64(t.width) || uint64(y)+uint64(buf.Height) > uint64(t.height) {
		return PixelBuffer{}, fmt.Errorf("%w: update region (%d,%d)+%dx%d exceeds texture %dx%d", ErrInvalidTexture, x, y, buf.Width, buf.Height, t.width, t.height)
	}
	if !t.acceptsUpdateFormat(buf.Format) {
		return PixelBuffer{}, fmt.Errorf("%w: update format %s does not match texture format %s", ErrInvalidTexture, buf.Format, t.format)
	}
	if dev == nil || dev.IsLost() {
		return PixelBuffer{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	return t.storagePixels(buf), nil
}

func (t *GPUTexture) applyRegionMip0(dev *gpu.Device, x, y uint32, buf PixelBuffer) {
	bpp := pixelBytesPerPixel(t.format)
	stride := buf.Stride
	if stride == 0 {
		stride = buf.Width * bpp
	}
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture:    t.tex,
		MipLevel:   0,
		ArrayLayer: 0,
		OriginX:    x,
		OriginY:    y,
		Width:      uint32(buf.Width),
		Height:     uint32(buf.Height),
	}, buf.Pixels, gpu.DataLayout{
		BytesPerRow:  uint32(stride),
		RowsPerImage: uint32(buf.Height),
	})
	if t.cpuPixels != nil {
		copyRegionIntoTightPixels(t.cpuPixels, int(t.width), int(x), int(y), buf, bpp)
		t.cpuGen++
	}
}

func (t *GPUTexture) writeRegionMip0(dev *gpu.Device, x, y uint32, buf PixelBuffer) error {
	buf, err := validateRegionWrite(t, dev, x, y, buf)
	if err != nil {
		return err
	}
	t.applyRegionMip0(dev, x, y, buf)
	return nil
}

// UpdateMip replaces the pixels of a single mipmap level of t without modifying any other mip level.
//
// level must be less than t.MipLevels(), buf must have exact dimensions [gpu.MipSize](t.Width(), t.Height(), level), and buf's format must be compatible with t.Format(). Works on both owned and writable wrapped textures.
func (t *GPUTexture) UpdateMip(dev *gpu.Device, level uint32, buf PixelBuffer) error {
	if err := validateWritable2DTexture(t); err != nil {
		return err
	}
	if level >= t.mipLevels {
		return fmt.Errorf("%w: mip level %d out of range [0, %d)", ErrInvalidTexture, level, t.mipLevels)
	}
	if err := buf.Validate(); err != nil {
		return err
	}
	mw, mh := gpu.MipSize(t.width, t.height, level)
	if uint32(buf.Width) != mw || uint32(buf.Height) != mh {
		return fmt.Errorf("%w: mip level %d update size %dx%d does not match expected %dx%d", ErrInvalidTexture, level, buf.Width, buf.Height, mw, mh)
	}
	if !t.acceptsUpdateFormat(buf.Format) {
		return fmt.Errorf("%w: update format %s does not match texture format %s", ErrInvalidTexture, buf.Format, t.format)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	buf = t.storagePixels(buf)
	bpp := pixelBytesPerPixel(t.format)
	stride := buf.Stride
	if stride == 0 {
		stride = buf.Width * bpp
	}
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture:    t.tex,
		MipLevel:   level,
		ArrayLayer: 0,
		OriginX:    0,
		OriginY:    0,
		Width:      mw,
		Height:     mh,
	}, buf.Pixels, gpu.DataLayout{
		BytesPerRow:  uint32(stride),
		RowsPerImage: mh,
	})
	if level == 0 && t.cpuPixels != nil {
		t.cpuPixels = copyTightPixels(t.cpuPixels, buf, t.format)
		t.cpuGen++
	}
	return nil
}

// GenerateMipmaps populates mip levels 1..MipLevels-1 from mip 0 on the GPU.
//
// When dev supports [gpu.Features].MipmapGeneration, GenerateMipmaps delegates to [gpu.Device.GenerateMipmaps]. Otherwise (or if the backend reports [gpu.ErrUnsupported]), if t's underlying texture has [gpu.TextureSampled] and [gpu.TextureRenderAttachment] usage (including textures uploaded with [TextureUpload.GPUMipmaps]), it encodes and submits a fullscreen 2x2 box-downsample shader chain via dev.Submit. Do not call GenerateMipmaps between BeginFrame and EndFrame (such as inside a gpu.View OnFrame callback) when falling back to the shader path; use [GPUTexture.GenerateMipmapsPass] with the active [*gpu.Frame] or [*gpu.Encoder] instead. For non-owning wrappers (such as [WrapGPUTexture]), the shader fallback uses ephemeral per-call scratch resources that are closed immediately after submission so dropping the wrapper never leaks GPU resources or [Resources] entries. If neither path is supported by dev and t's usage flags, GenerateMipmaps returns [gpu.ErrUnsupported].
func (t *GPUTexture) GenerateMipmaps(dev *gpu.Device) error {
	td, err := validateMipGenTexture(t, dev)
	if err != nil {
		return err
	}
	if t.mipLevels <= 1 {
		return nil
	}
	if dev.Features().MipmapGeneration {
		err := dev.GenerateMipmaps(t.tex)
		if err == nil {
			return nil
		}
		if !errors.Is(err, gpu.ErrUnsupported) {
			return err
		}
	}
	if (td.Dimension == gpu.Dim2D || td.Dimension == gpu.Dim2DArray) &&
		td.Usage&gpu.TextureSampled != 0 && td.Usage&gpu.TextureRenderAttachment != 0 {
		mipLabel := t.label
		if mipLabel != "" {
			mipLabel += ".mipgen"
		}
		if t.nonOwning {
			// Non-owning wrappers (WrapGPUTexture, RenderTexture.GPUTexture, FramebufferSnapshot.Texture) have no owning scope; release scratch resources right after Submit so dropping the wrapper never leaks GPU objects or Resources() entries.
			tmp := newMipDownsampler(nil, mipLabel, "texture", false)
			defer func() { _ = tmp.Close() }()
			enc := dev.BeginEncoder()
			if err := tmp.Record(dev, enc, t.tex); err != nil {
				return wrapGPUTextureMipGenError(err)
			}
			dev.Submit(enc.Finish())
			return nil
		}
		if t.mipGen == nil {
			t.mipGen = newMipDownsampler(t.cx, mipLabel, "texture", t.retained)
		}
		enc := dev.BeginEncoder()
		if err := t.mipGen.Record(dev, enc, t.tex); err != nil {
			return wrapGPUTextureMipGenError(err)
		}
		dev.Submit(enc.Finish())
		return nil
	}
	return gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: GPU mipmap generation requires Features.MipmapGeneration or TextureRenderAttachment usage"}
}

// GenerateMipmapsPass records pass-ordered fullscreen 2x2 box-downsample render passes onto target (a [*gpu.Encoder] or [*gpu.Frame]) populating mip levels 1..MipLevels-1 from mip 0 without submitting a command buffer.
//
// Use GenerateMipmapsPass inside live gpu.View OnFrame callbacks (or mid-encoder after rendering into mip 0). t must be an owned, single-sampled [gpu.Dim2D] or [gpu.Dim2DArray] texture with [gpu.TextureSampled] and [gpu.TextureRenderAttachment] usage (such as one uploaded with [TextureUpload.GPUMipmaps]). For [RenderTexture] or [FramebufferSnapshot] views, call [RenderTexture.GenerateMipmapsPass] or [FramebufferSnapshot.Capture] directly.
func (t *GPUTexture) GenerateMipmapsPass(dev *gpu.Device, target RenderPassTarget) error {
	td, err := validateMipGenTexture(t, dev)
	if err != nil {
		return err
	}
	if isNilPassTarget(target) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if t.nonOwning {
		return fmt.Errorf("%w: GenerateMipmapsPass requires an owned GPUTexture (use RenderTexture.GenerateMipmapsPass, FramebufferSnapshot.Capture, or standalone GenerateMipmaps outside an active frame)", ErrInvalidTexture)
	}
	if t.mipLevels <= 1 {
		return nil
	}
	if (td.Dimension != gpu.Dim2D && td.Dimension != gpu.Dim2DArray) ||
		td.Usage&gpu.TextureSampled == 0 || td.Usage&gpu.TextureRenderAttachment == 0 {
		return gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: pass-ordered GPU mipmap generation requires Dim2D or Dim2DArray with TextureSampled and TextureRenderAttachment usage"}
	}
	if t.mipGen == nil {
		mipLabel := t.label
		if mipLabel != "" {
			mipLabel += ".mipgen"
		}
		t.mipGen = newMipDownsampler(t.cx, mipLabel, "texture", t.retained)
	}
	return wrapGPUTextureMipGenError(t.mipGen.Record(dev, target, t.tex))
}

func validateMipGenTexture(t *GPUTexture, dev *gpu.Device) (gpu.TextureDesc, error) {
	if t == nil || !t.Valid() {
		return gpu.TextureDesc{}, fmt.Errorf("%w: texture is not valid", ErrInvalidTexture)
	}
	if dev == nil || dev.IsLost() {
		return gpu.TextureDesc{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if t.tex.Imported() {
		return gpu.TextureDesc{}, fmt.Errorf("%w: cannot generate mipmaps for an imported external texture", ErrInvalidTexture)
	}
	if t.format.IsCompressed() || t.format.IsDepthStencil() {
		return gpu.TextureDesc{}, fmt.Errorf("%w: cannot generate mipmaps for texture format %s", ErrInvalidTexture, t.format)
	}
	td := t.tex.Desc()
	if td.SampleCount > 1 {
		return gpu.TextureDesc{}, fmt.Errorf("%w: cannot generate mipmaps for multisampled texture", ErrInvalidTexture)
	}
	return td, nil
}

func wrapGPUTextureMipGenError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrInvalidRenderTexture) {
		return fmt.Errorf("%w: %v", ErrInvalidTexture, err)
	}
	return err
}

// Owned reports whether t owns its underlying [gpu.Texture] and releases it on [GPUTexture.Close]. It returns false for a nil receiver and for non-owning views created by [WrapGPUTexture], [RenderTexture.GPUTexture], or [FramebufferSnapshot.Texture].
func (t *GPUTexture) Owned() bool {
	return t != nil && !t.nonOwning
}

// Texture returns the underlying [gpu.Texture], or nil for a nil receiver.
func (t *GPUTexture) Texture() *gpu.Texture {
	if t == nil {
		return nil
	}
	return t.tex
}

// Width returns the base level width in texels, or zero for a nil receiver.
func (t *GPUTexture) Width() uint32 {
	if t == nil {
		return 0
	}
	return t.width
}

// Height returns the base level height in texels, or zero for a nil receiver.
func (t *GPUTexture) Height() uint32 {
	if t == nil {
		return 0
	}
	return t.height
}

// MipLevels returns the number of mipmap levels uploaded (1 without mipmaps), or zero for a nil receiver.
func (t *GPUTexture) MipLevels() uint32 {
	if t == nil {
		return 0
	}
	return t.mipLevels
}

// Layers returns the number of array layers (1 for standard 2D textures), or zero for a nil receiver.
func (t *GPUTexture) Layers() uint32 {
	if t == nil {
		return 0
	}
	return max(t.layers, 1)
}

// IsArray reports whether t is a valid [gpu.Dim2DArray] texture, such as one [LoadKTX2] uploads with [KTX2Upload].Array, which a shader samples as a texture_2d_array even when it has one layer.
func (t *GPUTexture) IsArray() bool {
	return t.Valid() && t.tex.Desc().Dimension == gpu.Dim2DArray
}

// Format returns the GPU texture format, or [gpu.FormatUndefined] for a nil receiver.
func (t *GPUTexture) Format() gpu.TextureFormat {
	if t == nil {
		return gpu.FormatUndefined
	}
	return t.format
}

// RequestedFormat returns the format the uploaded pixels asked for ([gpu.FormatRGBA8UnormSRGB] for an sRGB upload), which differs from [GPUTexture.Format] when the device lacked it and the upload fell back to RGBA16Float or RGBA8. It is [gpu.FormatUndefined] for a nil receiver.
func (t *GPUTexture) RequestedFormat() gpu.TextureFormat {
	if t == nil {
		return gpu.FormatUndefined
	}
	if t.requested == gpu.FormatUndefined {
		return t.format
	}
	return t.requested
}

// SRGB reports whether the texture decodes sRGB RGB channels to linear light on sample.
func (t *GPUTexture) SRGB() bool {
	return t != nil && t.format.IsSRGB()
}

// ByteSize returns the total GPU memory across all uploaded mipmap levels and array layers, for [RenderStats] and [Budget] accounting. It is zero for a nil texture.
func (t *GPUTexture) ByteSize() uint64 {
	if t == nil || t.width == 0 || t.height == 0 {
		return 0
	}
	var perLayer uint64
	for lvl := range max(t.mipLevels, 1) {
		mw, mh := gpu.MipSize(t.width, t.height, lvl)
		perLayer += t.format.ByteSize(mw, mh)
	}
	return perLayer * uint64(max(t.layers, 1))
}

// Valid reports whether the texture is open and belongs to a live device.
func (t *GPUTexture) Valid() bool {
	return t != nil && t.tex.Valid()
}

// Close releases the underlying [gpu.Texture] now rather than when its scope is disposed, or detaches the wrapper without closing the caller's [gpu.Texture] when created by [WrapGPUTexture]. It is safe to call on a nil receiver or more than once.
func (t *GPUTexture) Close() error {
	if t == nil {
		return nil
	}
	var first error
	if t.mipGen != nil {
		first = t.mipGen.Close()
		t.mipGen = nil
	}
	if t.tex == nil {
		return first
	}
	untrackGPUResource(t.trackID)
	t.trackID = 0
	t.cpuPixels = nil
	tex := t.tex
	t.tex = nil
	if t.nonOwning {
		return first
	}
	if err := tex.Close(); err != nil && first == nil {
		first = err
	}
	return first
}

// SamplerOptions configures texture filtering, coordinate wrapping, and optional depth comparison for [NewGPUSampler].
//
// Its zero value uses nearest filtering and clamp-to-edge wrapping (matching [gpu.SamplerDesc]). Use [SamplerLinearRepeat], [SamplerLinearClamp], [SamplerLinearMirror], [SamplerNearestRepeat], [SamplerNearestClamp], or [SamplerDepthCompare] for common presets.
type SamplerOptions struct {
	Label         string
	MinFilter     gpu.FilterMode
	MagFilter     gpu.FilterMode
	MipmapFilter  gpu.FilterMode
	AddressU      gpu.AddressMode
	AddressV      gpu.AddressMode
	AddressW      gpu.AddressMode
	MinLOD        float32
	MaxLOD        float32         // 0 defaults to 32 (unbounded)
	Compare       gpu.CompareFunc // optional comparison function for sampler_comparison; CompareUndefined (0) creates a regular sampler
	MaxAnisotropy uint16          // 0 or 1 disables anisotropic filtering; >1 requires linear min, mag and mipmap filters (WebGPU rule)
	Retained      bool
}

// SamplerLinearRepeat returns trilinear filtering with repeating U/V/W coordinates, suited to tiled 3D surfaces.
func SamplerLinearRepeat() SamplerOptions {
	return SamplerOptions{
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressRepeat,
		AddressV:     gpu.AddressRepeat,
		AddressW:     gpu.AddressRepeat,
	}
}

// SamplerLinearClamp returns trilinear filtering with clamp-to-edge wrapping, suited to non-repeating textures and UI/decals.
func SamplerLinearClamp() SamplerOptions {
	return SamplerOptions{
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
	}
}

// SamplerLinearMirror returns trilinear filtering with mirrored-repeat wrapping on U/V/W.
func SamplerLinearMirror() SamplerOptions {
	return SamplerOptions{
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressMirrorRepeat,
		AddressV:     gpu.AddressMirrorRepeat,
		AddressW:     gpu.AddressMirrorRepeat,
	}
}

// SamplerNearestRepeat returns nearest-neighbor filtering with repeating U/V/W coordinates, suited to tiled pixel-art surfaces.
func SamplerNearestRepeat() SamplerOptions {
	return SamplerOptions{
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressRepeat,
		AddressV:     gpu.AddressRepeat,
		AddressW:     gpu.AddressRepeat,
	}
}

// SamplerNearestClamp returns nearest-neighbor filtering with clamp-to-edge wrapping, suited to crisp pixel-art sprites, lookup tables, and non-comparison depth texture reads.
func SamplerNearestClamp() SamplerOptions {
	return SamplerOptions{
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
	}
}

// SamplerDepthCompare returns a clamp-to-edge comparison sampler suited to hardware PCF sampling of [gpu.FormatDepth32Float] / [gpu.FormatDepth24Plus] shadow maps via textureSampleCompare / textureSampleCompareLevel. Zero compare defaults to [gpu.CompareLessEqual].
func SamplerDepthCompare(compare gpu.CompareFunc) SamplerOptions {
	if compare == gpu.CompareUndefined {
		compare = gpu.CompareLessEqual
	}
	return SamplerOptions{
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Compare:      compare,
	}
}

// Validate checks that every filter mode, address mode, LOD bound and anisotropy setting is valid across all NSGo GPU backends (including WebGPU's requirement that MaxAnisotropy > 1 uses linear min, mag and mipmap filtering). Every error wraps [ErrInvalidSampler].
func (o SamplerOptions) Validate() error {
	if !validFilterMode(o.MinFilter) {
		return fmt.Errorf("%w: invalid min filter %d", ErrInvalidSampler, o.MinFilter)
	}
	if !validFilterMode(o.MagFilter) {
		return fmt.Errorf("%w: invalid mag filter %d", ErrInvalidSampler, o.MagFilter)
	}
	if !validFilterMode(o.MipmapFilter) {
		return fmt.Errorf("%w: invalid mipmap filter %d", ErrInvalidSampler, o.MipmapFilter)
	}
	if !validAddressMode(o.AddressU) {
		return fmt.Errorf("%w: invalid address mode U %d", ErrInvalidSampler, o.AddressU)
	}
	if !validAddressMode(o.AddressV) {
		return fmt.Errorf("%w: invalid address mode V %d", ErrInvalidSampler, o.AddressV)
	}
	if !validAddressMode(o.AddressW) {
		return fmt.Errorf("%w: invalid address mode W %d", ErrInvalidSampler, o.AddressW)
	}
	if !finite(o.MinLOD) || o.MinLOD < 0 {
		return fmt.Errorf("%w: MinLOD %v must be finite and non-negative", ErrInvalidSampler, o.MinLOD)
	}
	if !finite(o.MaxLOD) || o.MaxLOD < 0 {
		return fmt.Errorf("%w: MaxLOD %v must be finite and non-negative", ErrInvalidSampler, o.MaxLOD)
	}
	maxLOD := o.MaxLOD
	if maxLOD == 0 {
		maxLOD = 32
	}
	if maxLOD < o.MinLOD {
		return fmt.Errorf("%w: MaxLOD (%g) must be >= MinLOD (%g)", ErrInvalidSampler, maxLOD, o.MinLOD)
	}
	if !validCompareFunc(o.Compare) {
		return fmt.Errorf("%w: invalid compare function %d", ErrInvalidSampler, o.Compare)
	}
	if o.MaxAnisotropy > 1 {
		if o.MinFilter != gpu.FilterLinear || o.MagFilter != gpu.FilterLinear || o.MipmapFilter != gpu.FilterLinear {
			return fmt.Errorf("%w: MaxAnisotropy %d requires linear min, mag and mipmap filters", ErrInvalidSampler, o.MaxAnisotropy)
		}
	}
	return nil
}

// Desc converts o into a [gpu.SamplerDesc], applying defaults (MaxLOD 0 -> 32, MaxAnisotropy 0 -> 1).
func (o SamplerOptions) Desc() gpu.SamplerDesc {
	maxLOD := o.MaxLOD
	if maxLOD == 0 {
		maxLOD = 32
	}
	maxAniso := o.MaxAnisotropy
	if maxAniso == 0 {
		maxAniso = 1
	}
	return gpu.SamplerDesc{
		Label:         o.Label,
		MinFilter:     o.MinFilter,
		MagFilter:     o.MagFilter,
		MipmapFilter:  o.MipmapFilter,
		AddressU:      o.AddressU,
		AddressV:      o.AddressV,
		AddressW:      o.AddressW,
		MinLOD:        o.MinLOD,
		MaxLOD:        maxLOD,
		Compare:       o.Compare,
		MaxAnisotropy: maxAniso,
		Retained:      o.Retained,
	}
}

// GPUSampler is a sampler allocated on an NSGo [gpu.Device]. Its underlying [gpu.Sampler] belongs to the [core.Scope] passed to [NewGPUSampler] and is released when that scope is disposed or when [GPUSampler.Close] is called.
type GPUSampler struct {
	sampler *gpu.Sampler
	opts    SamplerOptions
}

// NewGPUSampler validates opts and creates a [GPUSampler] on dev, scoped to cx. Invalid options return an error wrapping [ErrInvalidSampler] before anything is created; a nil or lost device returns [gpu.ErrDeviceLost].
func NewGPUSampler(cx *core.Scope, dev *gpu.Device, opts SamplerOptions) (*GPUSampler, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	desc := opts.Desc()
	if desc.Label == "" {
		desc.Label = "render3d.sampler"
	}
	samp, err := dev.CreateSampler(cx, desc)
	if err != nil {
		return nil, err
	}
	normalized := opts
	normalized.MaxLOD = desc.MaxLOD
	normalized.MaxAnisotropy = desc.MaxAnisotropy
	return &GPUSampler{
		sampler: samp,
		opts:    normalized,
	}, nil
}

// Sampler returns the underlying [gpu.Sampler], or nil for a nil receiver.
func (s *GPUSampler) Sampler() *gpu.Sampler {
	if s == nil {
		return nil
	}
	return s.sampler
}

// Options returns the normalized [SamplerOptions] used to create s, or the zero value for a nil receiver.
func (s *GPUSampler) Options() SamplerOptions {
	if s == nil {
		return SamplerOptions{}
	}
	return s.opts
}

// Valid reports whether the sampler is open and belongs to a live device.
func (s *GPUSampler) Valid() bool {
	return s != nil && s.sampler.Valid()
}

// Close releases the underlying [gpu.Sampler] now rather than when its scope is disposed. It is safe to call on a nil receiver or more than once.
func (s *GPUSampler) Close() error {
	if s == nil || s.sampler == nil {
		return nil
	}
	return s.sampler.Close()
}

// TextureBindingLayout creates a bind group layout with a fragment-visible sampled 2D texture at binding 0 and its sampler at binding 1. Place it at whichever group slot your pipeline reserves for textures (for example group 1 alongside [CameraGroup] at group 0).
func TextureBindingLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	return dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "render3d.texture",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
}

// BindTexture creates a bind group matching [TextureBindingLayout], binding tex at binding 0 and samp at binding 1. When both tex and samp were created with Retained set, NSGo automatically restores the bind group after a device loss.
func BindTexture(cx *core.Scope, dev *gpu.Device, layout *gpu.BindGroupLayout, tex *GPUTexture, samp *GPUSampler) (*gpu.BindGroup, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if layout == nil || !layout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid texture bind group layout"}
	}
	if !tex.Valid() {
		return nil, fmt.Errorf("%w: texture is not valid", ErrInvalidTexture)
	}
	if !samp.Valid() {
		return nil, fmt.Errorf("%w: sampler is not valid", ErrInvalidSampler)
	}
	return dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  "render3d.texture",
		Layout: layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: tex.tex},
			{Binding: 1, Sampler: samp.sampler},
		},
	})
}

func resolveTextureFormat(bufFormat gpu.TextureFormat, srgb bool) (gpu.TextureFormat, error) {
	switch bufFormat {
	case gpu.FormatUndefined:
		if srgb {
			return gpu.FormatRGBA8UnormSRGB, nil
		}
		return gpu.FormatRGBA8Unorm, nil
	case gpu.FormatRGBA8Unorm:
		if srgb {
			return gpu.FormatRGBA8UnormSRGB, nil
		}
		return gpu.FormatRGBA8Unorm, nil
	case gpu.FormatRGBA8UnormSRGB:
		return gpu.FormatRGBA8UnormSRGB, nil
	case gpu.FormatRG8Unorm, gpu.FormatR8Unorm, gpu.FormatRGBA16Float, gpu.FormatR32Float, gpu.FormatRGBA32Float:
		if srgb {
			return gpu.FormatUndefined, fmt.Errorf("%w: sRGB requires RGBA8 format, got %s", ErrInvalidTexture, bufFormat)
		}
		return bufFormat, nil
	default:
		return gpu.FormatUndefined, fmt.Errorf("%w: unsupported pixel format %s", ErrInvalidTexture, bufFormat)
	}
}

func compatibleUpdateFormat(texFormat, bufFormat gpu.TextureFormat) bool {
	if bufFormat == texFormat {
		return true
	}
	if texFormat == gpu.FormatRGBA8Unorm || texFormat == gpu.FormatRGBA8UnormSRGB {
		return bufFormat == gpu.FormatUndefined || bufFormat == gpu.FormatRGBA8Unorm || bufFormat == gpu.FormatRGBA8UnormSRGB
	}
	return false
}

// acceptsUpdateFormat reports whether t takes pixels of bufFormat: a format compatible with its storage format, or the float format it was uploaded with when the device stored that as another format.
func (t *GPUTexture) acceptsUpdateFormat(bufFormat gpu.TextureFormat) bool {
	return compatibleUpdateFormat(t.format, bufFormat) || (isFloatPixelFormat(bufFormat) && bufFormat == t.RequestedFormat())
}

// storagePixels returns buf, which t accepts ([GPUTexture.acceptsUpdateFormat]), re-encoded in t's storage format when it is a float buffer of another format.
func (t *GPUTexture) storagePixels(buf PixelBuffer) PixelBuffer {
	if isFloatPixelFormat(buf.Format) && buf.Format != t.format {
		return convertPixelBuffer(buf, t.format)
	}
	return buf
}

func validFilterMode(m gpu.FilterMode) bool {
	return m == gpu.FilterNearest || m == gpu.FilterLinear
}

func validAddressMode(m gpu.AddressMode) bool {
	return m == gpu.AddressClampToEdge || m == gpu.AddressRepeat || m == gpu.AddressMirrorRepeat
}

func validCompareFunc(c gpu.CompareFunc) bool {
	return c >= gpu.CompareUndefined && c <= gpu.CompareAlways
}

func validateWritable2DTexture(t *GPUTexture) error {
	if t == nil || !t.Valid() {
		return fmt.Errorf("%w: texture is not valid", ErrInvalidTexture)
	}
	if t.tex.Imported() {
		return fmt.Errorf("%w: cannot write to an imported external texture", ErrInvalidTexture)
	}
	td := t.tex.Desc()
	if td.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: texture update requires a 2D texture, got dimension %d", ErrInvalidTexture, td.Dimension)
	}
	if td.SampleCount > 1 {
		return fmt.Errorf("%w: cannot write to a multisampled texture", ErrInvalidTexture)
	}
	if td.Usage&gpu.TextureCopyDst == 0 {
		return fmt.Errorf("%w: texture does not allow writes (missing TextureCopyDst usage)", ErrInvalidTexture)
	}
	if t.format.IsCompressed() {
		return fmt.Errorf("%w: cannot write uncompressed pixels into compressed texture format %s", ErrInvalidTexture, t.format)
	}
	if pixelBytesPerPixel(t.format) == 0 {
		return fmt.Errorf("%w: texture format %s is not supported for PixelBuffer updates", ErrInvalidTexture, t.format)
	}
	return nil
}

func uploadTextureMip0(dev *gpu.Device, tex *gpu.Texture, buf PixelBuffer, format gpu.TextureFormat) {
	if isFloatPixelFormat(buf.Format) && buf.Format != format {
		buf = convertPixelBuffer(buf, format)
	}
	bpp := pixelBytesPerPixel(format)
	stride := buf.Stride
	if stride == 0 {
		stride = buf.Width * bpp
	}
	dev.WriteTextureMip(tex, 0, 0, buf.Pixels, uint32(stride))
}

func uploadTextureWithOptions(dev *gpu.Device, tex *gpu.Texture, buf PixelBuffer, format gpu.TextureFormat, mipLevels uint32, gpuMipmaps bool, coverageCutoff float32) error {
	// GPU mipmap generation cannot rescale alpha, so a texture that preserves alpha coverage builds its chain on the CPU.
	coverage := coverageCutoff > 0 && coverageCutoff <= 1 && pixelBytesPerPixel(format) == 4
	if mipLevels > 1 && gpuMipmaps && !coverage && dev.Features().MipmapGeneration {
		uploadTextureMip0(dev, tex, buf, format)
		err := dev.GenerateMipmaps(tex)
		if err == nil {
			return nil
		}
		if !errors.Is(err, gpu.ErrUnsupported) {
			return err
		}
	}
	uploadTextureLevels(dev, tex, buf, format, mipLevels, coverageCutoff)
	return nil
}

func copyRegionIntoTightPixels(dst []byte, dstWidth, x, y int, buf PixelBuffer, bpp int) {
	if bpp == 0 || buf.Width <= 0 || buf.Height <= 0 {
		return
	}
	srcRowBytes := buf.Width * bpp
	srcStride := buf.Stride
	if srcStride == 0 {
		srcStride = srcRowBytes
	}
	dstStride := dstWidth * bpp
	for row := range buf.Height {
		dOff := (y+row)*dstStride + x*bpp
		sOff := row * srcStride
		copy(dst[dOff:dOff+srcRowBytes], buf.Pixels[sOff:sOff+srcRowBytes])
	}
}

func uploadTextureLevels(dev *gpu.Device, tex *gpu.Texture, buf PixelBuffer, format gpu.TextureFormat, mipLevels uint32, coverageCutoff float32) {
	if isFloatPixelFormat(buf.Format) && (buf.Format != format || mipLevels > 1) {
		w, h := uint32(buf.Width), uint32(buf.Height)
		bpp := uint32(pixelBytesPerPixel(format))
		for lvl, data := range floatTextureLevels(buf, format, mipLevels) {
			mw, _ := gpu.MipSize(w, h, uint32(lvl))
			dev.WriteTextureMip(tex, uint32(lvl), 0, data, mw*bpp)
		}
		return
	}
	bpp := pixelBytesPerPixel(format)
	w, h := buf.Width, buf.Height
	rowBytes := w * bpp
	stride := buf.Stride
	if stride == 0 {
		stride = rowBytes
	}

	if mipLevels <= 1 {
		dev.WriteTextureMip(tex, 0, 0, buf.Pixels, uint32(stride))
		return
	}

	// Pack level 0 tightly once so every subsequent mip level downsamples contiguous rows.
	var packedPoolPtr *[]byte
	var cur []byte
	if stride == rowBytes {
		cur = buf.Pixels[:rowBytes*h]
	} else {
		packedPoolPtr, cur = getMipScratch(rowBytes * h)
		for y := range h {
			copy(cur[y*rowBytes:(y+1)*rowBytes], buf.Pixels[y*stride:y*stride+rowBytes])
		}
		defer putMipScratch(packedPoolPtr)
	}
	dev.WriteTextureMip(tex, 0, 0, cur, uint32(rowBytes))

	srgb := format.IsSRGB()
	if srgb && bpp == 4 {
		ensureSRGBLUTs()
	}

	// Reuse at most two pooled ping-pong mip buffers across the entire chain.
	lvl1W, lvl1H := max(1, w>>1), max(1, h>>1)
	bufAPtr, bufA := getMipScratch(lvl1W * lvl1H * bpp)
	defer putMipScratch(bufAPtr)
	// Coverage-scaled levels go to a third buffer, so each level still downsamples from the unscaled one above it.
	cov, coverage := newAlphaCoverage(cur, w, h, bpp, coverageCutoff)
	var scaled []byte
	if coverage {
		defer cov.release()
		var scaledPtr *[]byte
		scaledPtr, scaled = getMipScratch(lvl1W * lvl1H * bpp)
		defer putMipScratch(scaledPtr)
	}
	var bufBPtr *[]byte
	var bufB []byte
	if mipLevels > 2 {
		lvl2W, lvl2H := max(1, lvl1W>>1), max(1, lvl1H>>1)
		bufBPtr, bufB = getMipScratch(lvl2W * lvl2H * bpp)
		defer putMipScratch(bufBPtr)
	}

	curW, curH := w, h
	for lvl := uint32(1); lvl < mipLevels; lvl++ {
		nextW := max(1, curW>>1)
		nextH := max(1, curH>>1)
		var dst []byte
		if lvl&1 == 1 {
			dst = bufA[:nextW*nextH*bpp]
		} else {
			dst = bufB[:nextW*nextH*bpp]
		}
		downsamplePixelsBoxInto(dst, cur, curW, curH, nextW, nextH, bpp, srgb)
		cur = dst
		curW, curH = nextW, nextH
		level := cur
		if coverage {
			level = cov.remap(scaled[:len(cur)], cur, curW, curH)
		}
		dev.WriteTextureMip(tex, lvl, 0, level, uint32(curW*bpp))
	}
}

func packPixelRows(src []byte, w, h, bpp, stride int) []byte {
	rowBytes := w * bpp
	if stride == rowBytes {
		return src[:rowBytes*h]
	}
	out := make([]byte, rowBytes*h)
	for y := range h {
		copy(out[y*rowBytes:(y+1)*rowBytes], src[y*stride:y*stride+rowBytes])
	}
	return out
}

// copyTightPixels copies buf's rows without stride padding into dst's storage when it is large enough, or into a new slice.
func copyTightPixels(dst []byte, buf PixelBuffer, format gpu.TextureFormat) []byte {
	bpp := pixelBytesPerPixel(format)
	if bpp == 0 || buf.Width <= 0 || buf.Height <= 0 {
		return nil
	}
	rowBytes := buf.Width * bpp
	stride := buf.Stride
	if stride == 0 {
		stride = rowBytes
	}
	need := rowBytes * buf.Height
	out := dst[:0]
	if cap(out) < need {
		out = make([]byte, need)
	} else {
		out = out[:need]
	}
	for y := range buf.Height {
		copy(out[y*rowBytes:(y+1)*rowBytes], buf.Pixels[y*stride:y*stride+rowBytes])
	}
	return out
}

// downsamplePixelsBox downsamples tightly packed 8-bit channels (bpp 1, 2 or 4) into dstW x dstH using an area-weighted box filter. When srgb is true (RGBA8), RGB channels are averaged in linear light and re-encoded to sRGB while alpha is averaged linearly.
func downsamplePixelsBox(src []byte, srcW, srcH, dstW, dstH, bpp int, srgb bool) []byte {
	dst := make([]byte, dstW*dstH*bpp)
	downsamplePixelsBoxInto(dst, src, srcW, srcH, dstW, dstH, bpp, srgb)
	return dst
}

// DownsampleRGBA8BoxInto downsamples tightly packed RGBA8 pixels from srcW x srcH
// into dstW x dstH using an area-weighted box filter (in linear light for RGB
// when srgb is true, and linearly for alpha and non-sRGB images), matching
// [UploadTexturePixels] mip generation.
func DownsampleRGBA8BoxInto(dst, src []byte, srcW, srcH, dstW, dstH int, srgb bool) {
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return
	}
	if len(src) < srcW*srcH*4 || len(dst) < dstW*dstH*4 {
		return
	}
	downsamplePixelsBoxInto(dst, src, srcW, srcH, dstW, dstH, 4, srgb)
}

// DownsampleYCbCr420Box2x2RGBA8Into fuses 4:2:0 YCbCr->RGB conversion with an exact
// 2x2 area-weighted box downsample into tightly packed opaque RGBA8 in dst
// (dstW = bounds.Dx()/2, dstH = bounds.Dy()/2), producing output bit-identical to
// [PixelBufferFromImageRGBA8] followed by [DownsampleRGBA8BoxInto] without
// allocating or touching a full-resolution RGBA8 intermediate buffer.
//
// It returns false when src is not 4:2:0, bounds has negative or odd origin, odd
// width/height, or dst is too small; callers should fall back to separate
// conversion and downsampling in that case.
func DownsampleYCbCr420Box2x2RGBA8Into(dst []byte, src *image.YCbCr, bounds image.Rectangle, srgb bool) bool {
	if src == nil || src.SubsampleRatio != image.YCbCrSubsampleRatio420 {
		return false
	}
	minX, minY := bounds.Min.X, bounds.Min.Y
	w, h := bounds.Dx(), bounds.Dy()
	if minX < 0 || minY < 0 || (minX&1) != 0 || (minY&1) != 0 || w <= 0 || h <= 0 || (w&1) != 0 || (h&1) != 0 {
		return false
	}
	dstW, dstH := w>>1, h>>1
	dstRow := dstW * 4
	if len(dst) < dstRow*dstH {
		return false
	}
	yTab := &yCbCrYTab
	clamp := &yCbCrClampTab
	if srgb {
		ensureSRGBLUTs()
		sLUT := &srgbToLinearQuarter4K
		cLUT := &linearToSRGB4K
		tLUT := &linearToSRGBThresh4K
		for dy := range dstH {
			sy := minY + dy*2
			yi0 := src.YOffset(minX, sy)
			yi1 := yi0 + src.YStride
			ci := src.COffset(minX, sy)
			y0 := src.Y[yi0 : yi0+w : yi0+w]
			y1 := src.Y[yi1 : yi1+w : yi1+w]
			cbRow := src.Cb[ci : ci+dstW : ci+dstW]
			crRow := src.Cr[ci : ci+dstW : ci+dstW]
			d := dst[dy*dstRow : (dy+1)*dstRow : (dy+1)*dstRow]
			for dx, cb := range cbRow {
				cb1 := int32(cb) - 128
				cr1 := int32(crRow[dx]) - 128
				crR := 91881 * cr1
				cbCrG := -22554*cb1 - 46802*cr1
				cbB := 116130 * cb1

				_ = y0[1]
				_ = y1[1]
				_ = d[3]

				yy00 := yTab[y0[0]]
				r00 := clamp[uint32(yy00+crR)>>16&1023]
				g00 := clamp[uint32(yy00+cbCrG)>>16&1023]
				b00 := clamp[uint32(yy00+cbB)>>16&1023]

				yy01 := yTab[y0[1]]
				r01 := clamp[uint32(yy01+crR)>>16&1023]
				g01 := clamp[uint32(yy01+cbCrG)>>16&1023]
				b01 := clamp[uint32(yy01+cbB)>>16&1023]

				yy10 := yTab[y1[0]]
				r10 := clamp[uint32(yy10+crR)>>16&1023]
				g10 := clamp[uint32(yy10+cbCrG)>>16&1023]
				b10 := clamp[uint32(yy10+cbB)>>16&1023]

				yy11 := yTab[y1[1]]
				r11 := clamp[uint32(yy11+crR)>>16&1023]
				g11 := clamp[uint32(yy11+cbCrG)>>16&1023]
				b11 := clamp[uint32(yy11+cbB)>>16&1023]

				vr := sLUT[r00] + sLUT[r01] + sLUT[r10] + sLUT[r11]
				kr := cLUT[int(vr)]
				if vr >= tLUT[kr] {
					kr++
				}
				vg := sLUT[g00] + sLUT[g01] + sLUT[g10] + sLUT[g11]
				kg := cLUT[int(vg)]
				if vg >= tLUT[kg] {
					kg++
				}
				vb := sLUT[b00] + sLUT[b01] + sLUT[b10] + sLUT[b11]
				kb := cLUT[int(vb)]
				if vb >= tLUT[kb] {
					kb++
				}

				binary.LittleEndian.PutUint32(d, uint32(kr)|uint32(kg)<<8|uint32(kb)<<16|0xff000000)
				y0 = y0[2:]
				y1 = y1[2:]
				d = d[4:]
			}
		}
		return true
	}

	for dy := range dstH {
		sy := minY + dy*2
		yi0 := src.YOffset(minX, sy)
		yi1 := yi0 + src.YStride
		ci := src.COffset(minX, sy)
		y0 := src.Y[yi0 : yi0+w : yi0+w]
		y1 := src.Y[yi1 : yi1+w : yi1+w]
		cbRow := src.Cb[ci : ci+dstW : ci+dstW]
		crRow := src.Cr[ci : ci+dstW : ci+dstW]
		d := dst[dy*dstRow : (dy+1)*dstRow : (dy+1)*dstRow]
		for dx, cb := range cbRow {
			cb1 := int32(cb) - 128
			cr1 := int32(crRow[dx]) - 128
			crR := 91881 * cr1
			cbCrG := -22554*cb1 - 46802*cr1
			cbB := 116130 * cb1

			_ = y0[1]
			_ = y1[1]
			_ = d[3]

			yy00 := yTab[y0[0]]
			yy01 := yTab[y0[1]]
			yy10 := yTab[y1[0]]
			yy11 := yTab[y1[1]]

			r := uint32((int(clamp[uint32(yy00+crR)>>16&1023]) +
				int(clamp[uint32(yy01+crR)>>16&1023]) +
				int(clamp[uint32(yy10+crR)>>16&1023]) +
				int(clamp[uint32(yy11+crR)>>16&1023]) + 2) >> 2)
			g := uint32((int(clamp[uint32(yy00+cbCrG)>>16&1023]) +
				int(clamp[uint32(yy01+cbCrG)>>16&1023]) +
				int(clamp[uint32(yy10+cbCrG)>>16&1023]) +
				int(clamp[uint32(yy11+cbCrG)>>16&1023]) + 2) >> 2)
			b := uint32((int(clamp[uint32(yy00+cbB)>>16&1023]) +
				int(clamp[uint32(yy01+cbB)>>16&1023]) +
				int(clamp[uint32(yy10+cbB)>>16&1023]) +
				int(clamp[uint32(yy11+cbB)>>16&1023]) + 2) >> 2)

			binary.LittleEndian.PutUint32(d, r|g<<8|b<<16|0xff000000)
			y0 = y0[2:]
			y1 = y1[2:]
			d = d[4:]
		}
	}
	return true
}

type boxSpan struct {
	ix0, ix1      int
	wLeft, wRight float32
	invSumW       float32
}

type boxDownscaleScratch struct {
	spans []boxSpan
	hRow  []float32
	vRow  []float32
}

const maxPooledBoxScratchElems = 16384 // 64 KiB per float32 row

var boxDownscaleScratchPool = sync.Pool{
	New: func() any {
		return new(boxDownscaleScratch)
	},
}

func getBoxDownscaleScratch(dstW, bpp int) *boxDownscaleScratch {
	sc := boxDownscaleScratchPool.Get().(*boxDownscaleScratch)
	if cap(sc.spans) < dstW {
		sc.spans = make([]boxSpan, dstW)
	} else {
		sc.spans = sc.spans[:dstW]
	}
	elems := dstW * bpp
	if cap(sc.hRow) < elems {
		sc.hRow = make([]float32, elems)
	} else {
		sc.hRow = sc.hRow[:elems]
	}
	if cap(sc.vRow) < elems {
		sc.vRow = make([]float32, elems)
	} else {
		sc.vRow = sc.vRow[:elems]
	}
	return sc
}

func putBoxDownscaleScratch(sc *boxDownscaleScratch) {
	if sc == nil {
		return
	}
	if cap(sc.spans) <= 4096 && cap(sc.hRow) <= maxPooledBoxScratchElems && cap(sc.vRow) <= maxPooledBoxScratchElems {
		boxDownscaleScratchPool.Put(sc)
	}
}

func downsamplePixelsBoxInto(dst, src []byte, srcW, srcH, dstW, dstH, bpp int, srgb bool) {
	if srgb && bpp == 4 {
		ensureSRGBLUTs()
	}
	srcRow := srcW * bpp
	dstRow := dstW * bpp

	// Fast path for even dimensions: exact 2x2 box average.
	if srcW == dstW*2 && srcH == dstH*2 {
		if srgb && bpp == 4 {
			sLUT := &srgbToLinearQuarter4K
			cLUT := &linearToSRGB4K
			tLUT := &linearToSRGBThresh4K
			for dy := range dstH {
				sy0 := dy * 2 * srcRow
				r0 := src[sy0 : sy0+srcRow : sy0+srcRow]
				r1 := src[sy0+srcRow : sy0+2*srcRow : sy0+2*srcRow]
				dOff := dy * dstRow
				d := dst[dOff : dOff+dstRow : dOff+dstRow]
				for range dstW {
					_ = r0[7]
					_ = r1[7]
					_ = d[3]

					vr := sLUT[r0[0]] + sLUT[r0[4]] + sLUT[r1[0]] + sLUT[r1[4]]
					kr := cLUT[int(vr)]
					if vr >= tLUT[kr] {
						kr++
					}

					vg := sLUT[r0[1]] + sLUT[r0[5]] + sLUT[r1[1]] + sLUT[r1[5]]
					kg := cLUT[int(vg)]
					if vg >= tLUT[kg] {
						kg++
					}

					vb := sLUT[r0[2]] + sLUT[r0[6]] + sLUT[r1[2]] + sLUT[r1[6]]
					kb := cLUT[int(vb)]
					if vb >= tLUT[kb] {
						kb++
					}

					ka := byte((int(r0[3]) + int(r0[7]) + int(r1[3]) + int(r1[7]) + 2) >> 2)
					binary.LittleEndian.PutUint32(d, uint32(kr)|uint32(kg)<<8|uint32(kb)<<16|uint32(ka)<<24)

					r0 = r0[8:]
					r1 = r1[8:]
					d = d[4:]
				}
			}
			return
		}
		switch bpp {
		case 4:
			for dy := range dstH {
				sy0 := dy * 2 * srcRow
				r0 := src[sy0 : sy0+srcRow : sy0+srcRow]
				r1 := src[sy0+srcRow : sy0+2*srcRow : sy0+2*srcRow]
				dOff := dy * dstRow
				d := dst[dOff : dOff+dstRow : dOff+dstRow]
				for range dstW {
					_ = r0[7]
					_ = r1[7]
					_ = d[3]
					c0 := uint32((int(r0[0]) + int(r0[4]) + int(r1[0]) + int(r1[4]) + 2) >> 2)
					c1 := uint32((int(r0[1]) + int(r0[5]) + int(r1[1]) + int(r1[5]) + 2) >> 2)
					c2 := uint32((int(r0[2]) + int(r0[6]) + int(r1[2]) + int(r1[6]) + 2) >> 2)
					c3 := uint32((int(r0[3]) + int(r0[7]) + int(r1[3]) + int(r1[7]) + 2) >> 2)
					binary.LittleEndian.PutUint32(d, c0|c1<<8|c2<<16|c3<<24)
					r0 = r0[8:]
					r1 = r1[8:]
					d = d[4:]
				}
			}
		case 2:
			for dy := range dstH {
				sy0 := dy * 2 * srcRow
				r0 := src[sy0 : sy0+srcRow : sy0+srcRow]
				r1 := src[sy0+srcRow : sy0+2*srcRow : sy0+2*srcRow]
				dOff := dy * dstRow
				d := dst[dOff : dOff+dstRow : dOff+dstRow]
				for range dstW {
					_ = r0[3]
					_ = r1[3]
					_ = d[1]
					d[0] = byte((int(r0[0]) + int(r0[2]) + int(r1[0]) + int(r1[2]) + 2) >> 2)
					d[1] = byte((int(r0[1]) + int(r0[3]) + int(r1[1]) + int(r1[3]) + 2) >> 2)
					r0 = r0[4:]
					r1 = r1[4:]
					d = d[2:]
				}
			}
		case 1:
			for dy := range dstH {
				sy0 := dy * 2 * srcRow
				r0 := src[sy0 : sy0+srcRow : sy0+srcRow]
				r1 := src[sy0+srcRow : sy0+2*srcRow : sy0+2*srcRow]
				dOff := dy * dstRow
				d := dst[dOff : dOff+dstRow : dOff+dstRow]
				for dx := range dstW {
					sx := dx * 2
					d[dx] = byte((int(r0[sx]) + int(r0[sx+1]) + int(r1[sx]) + int(r1[sx+1]) + 2) >> 2)
				}
			}
		default:
			for dy := range dstH {
				sy0 := dy * 2 * srcRow
				sy1 := sy0 + srcRow
				dOff := dy * dstRow
				for dx := range dstW {
					sx0 := dx * 2 * bpp
					sx1 := sx0 + bpp
					i00 := sy0 + sx0
					i10 := sy0 + sx1
					i01 := sy1 + sx0
					i11 := sy1 + sx1
					out := dOff + dx*bpp
					for ch := range bpp {
						sum := int(src[i00+ch]) + int(src[i10+ch]) + int(src[i01+ch]) + int(src[i11+ch])
						dst[out+ch] = byte((sum + 2) >> 2)
					}
				}
			}
		}
		return
	}

	// Separable streaming area-weighted box filter for odd, 1-texel-tall/wide, or arbitrary aspect-preserving downscales.
	sc := getBoxDownscaleScratch(dstW, bpp)
	defer putBoxDownscaleScratch(sc)

	spans := sc.spans
	hRow := sc.hRow
	vRow := sc.vRow

	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)
	for dx := range dstW {
		sx0 := float64(dx) * scaleX
		sx1 := float64(dx+1) * scaleX
		ix0 := int(math.Floor(sx0))
		ix1 := min(srcW-1, int(math.Ceil(sx1))-1)
		wLeft := min(float64(ix0+1), sx1) - max(float64(ix0), sx0)
		var wRight, sumW float64
		if ix0 == ix1 {
			sumW = wLeft
		} else {
			wRight = min(float64(ix1+1), sx1) - max(float64(ix1), sx0)
			sumW = wLeft + float64(ix1-ix0-1) + wRight
		}
		inv := float32(0)
		if sumW > 0 {
			inv = float32(1.0 / sumW)
		}
		spans[dx] = boxSpan{
			ix0:     ix0,
			ix1:     ix1,
			wLeft:   float32(wLeft),
			wRight:  float32(wRight),
			invSumW: inv,
		}
	}

	sLUT := &srgbByteToLinearF32LUT
	elems := dstW * bpp
	_ = hRow[elems-1]
	_ = vRow[elems-1]
	resampleRow := func(sy int) {
		sRow := src[sy*srcRow : (sy+1)*srcRow : (sy+1)*srcRow]
		if srcW == dstW {
			switch {
			case srgb && bpp == 4:
				for dx := range dstW {
					off := dx * 4
					_ = sRow[off+3]
					_ = hRow[off+3]
					hRow[off+0] = sLUT[sRow[off+0]]
					hRow[off+1] = sLUT[sRow[off+1]]
					hRow[off+2] = sLUT[sRow[off+2]]
					hRow[off+3] = float32(sRow[off+3])
				}
			default:
				for i, v := range sRow {
					hRow[i] = float32(v)
				}
			}
			return
		}
		switch {
		case srgb && bpp == 4:
			for dx, sp := range spans {
				off := sp.ix0 * 4
				_ = sRow[off+3]
				wl := sp.wLeft
				s0 := sLUT[sRow[off+0]] * wl
				s1 := sLUT[sRow[off+1]] * wl
				s2 := sLUT[sRow[off+2]] * wl
				s3 := float32(sRow[off+3]) * wl
				if sp.ix1 > sp.ix0 {
					for sx := sp.ix0 + 1; sx < sp.ix1; sx++ {
						o := sx * 4
						_ = sRow[o+3]
						s0 += sLUT[sRow[o+0]]
						s1 += sLUT[sRow[o+1]]
						s2 += sLUT[sRow[o+2]]
						s3 += float32(sRow[o+3])
					}
					o := sp.ix1 * 4
					_ = sRow[o+3]
					wr := sp.wRight
					s0 += sLUT[sRow[o+0]] * wr
					s1 += sLUT[sRow[o+1]] * wr
					s2 += sLUT[sRow[o+2]] * wr
					s3 += float32(sRow[o+3]) * wr
				}
				d := dx * 4
				_ = hRow[d+3]
				inv := sp.invSumW
				hRow[d+0] = s0 * inv
				hRow[d+1] = s1 * inv
				hRow[d+2] = s2 * inv
				hRow[d+3] = s3 * inv
			}
		case bpp == 4:
			for dx, sp := range spans {
				off := sp.ix0 * 4
				_ = sRow[off+3]
				wl := sp.wLeft
				s0 := float32(sRow[off+0]) * wl
				s1 := float32(sRow[off+1]) * wl
				s2 := float32(sRow[off+2]) * wl
				s3 := float32(sRow[off+3]) * wl
				if sp.ix1 > sp.ix0 {
					for sx := sp.ix0 + 1; sx < sp.ix1; sx++ {
						o := sx * 4
						_ = sRow[o+3]
						s0 += float32(sRow[o+0])
						s1 += float32(sRow[o+1])
						s2 += float32(sRow[o+2])
						s3 += float32(sRow[o+3])
					}
					o := sp.ix1 * 4
					_ = sRow[o+3]
					wr := sp.wRight
					s0 += float32(sRow[o+0]) * wr
					s1 += float32(sRow[o+1]) * wr
					s2 += float32(sRow[o+2]) * wr
					s3 += float32(sRow[o+3]) * wr
				}
				d := dx * 4
				_ = hRow[d+3]
				inv := sp.invSumW
				hRow[d+0] = s0 * inv
				hRow[d+1] = s1 * inv
				hRow[d+2] = s2 * inv
				hRow[d+3] = s3 * inv
			}
		case bpp == 2:
			for dx, sp := range spans {
				off := sp.ix0 * 2
				wl := sp.wLeft
				s0 := float32(sRow[off+0]) * wl
				s1 := float32(sRow[off+1]) * wl
				if sp.ix1 > sp.ix0 {
					for sx := sp.ix0 + 1; sx < sp.ix1; sx++ {
						o := sx * 2
						s0 += float32(sRow[o+0])
						s1 += float32(sRow[o+1])
					}
					o := sp.ix1 * 2
					wr := sp.wRight
					s0 += float32(sRow[o+0]) * wr
					s1 += float32(sRow[o+1]) * wr
				}
				d := dx * 2
				inv := sp.invSumW
				hRow[d+0] = s0 * inv
				hRow[d+1] = s1 * inv
			}
		default: // bpp == 1
			for dx, sp := range spans {
				s0 := float32(sRow[sp.ix0]) * sp.wLeft
				if sp.ix1 > sp.ix0 {
					for sx := sp.ix0 + 1; sx < sp.ix1; sx++ {
						s0 += float32(sRow[sx])
					}
					s0 += float32(sRow[sp.ix1]) * sp.wRight
				}
				hRow[dx] = s0 * sp.invSumW
			}
		}
	}

	cachedSY := -1
	for dy := range dstH {
		sy0 := float64(dy) * scaleY
		sy1 := float64(dy+1) * scaleY
		iy0 := int(math.Floor(sy0))
		iy1 := min(srcH-1, int(math.Ceil(sy1))-1)

		sumWY := float32(0)
		for sy := iy0; sy <= iy1; sy++ {
			wy64 := min(float64(sy+1), sy1) - max(float64(sy), sy0)
			if wy64 <= 0 {
				continue
			}
			wy := float32(wy64)
			if sy != cachedSY {
				resampleRow(sy)
				cachedSY = sy
			}
			if sumWY == 0 {
				for i := range elems {
					vRow[i] = hRow[i] * wy
				}
			} else if wy == 1 {
				for i := range elems {
					vRow[i] += hRow[i]
				}
			} else {
				for i := range elems {
					vRow[i] += hRow[i] * wy
				}
			}
			sumWY += wy
		}
		if sumWY <= 0 {
			continue
		}
		invWY := float32(1.0) / sumWY
		dRow := dst[dy*dstRow : (dy+1)*dstRow : (dy+1)*dstRow]
		_ = dRow[dstRow-1]
		switch {
		case srgb && bpp == 4:
			cLUT := &linearToSRGB4K
			tLUT := &linearToSRGBThresh4K32
			invWY4K := invWY * 4096.0
			for dx := range dstW {
				o := dx * 4
				_ = vRow[o+3]
				r := uint32(linearToSRGB4KFast32(vRow[o+0]*invWY4K, cLUT, tLUT))
				g := uint32(linearToSRGB4KFast32(vRow[o+1]*invWY4K, cLUT, tLUT))
				b := uint32(linearToSRGB4KFast32(vRow[o+2]*invWY4K, cLUT, tLUT))
				a := uint32(clampByteF32(vRow[o+3] * invWY))
				binary.LittleEndian.PutUint32(dRow[o:], r|g<<8|b<<16|a<<24)
			}
		case bpp == 4:
			for dx := range dstW {
				o := dx * 4
				_ = vRow[o+3]
				c0 := uint32(clampByteF32(vRow[o+0] * invWY))
				c1 := uint32(clampByteF32(vRow[o+1] * invWY))
				c2 := uint32(clampByteF32(vRow[o+2] * invWY))
				c3 := uint32(clampByteF32(vRow[o+3] * invWY))
				binary.LittleEndian.PutUint32(dRow[o:], c0|c1<<8|c2<<16|c3<<24)
			}
		default:
			for i := range elems {
				dRow[i] = clampByteF32(vRow[i] * invWY)
			}
		}
	}
}

func linearToSRGB4KFast32(v4096 float32, cLUT *[4097]uint8, tLUT *[256]float32) uint8 {
	if !(v4096 > 0) {
		return 0
	}
	if v4096 >= 4096 {
		return 255
	}
	k := cLUT[int(v4096)]
	if v4096 >= tLUT[k] {
		k++
	}
	return k
}

func clampByteF32(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func linearToSRGBByte(v float64) uint8 {
	ensureSRGBLUTs()
	return linearToSRGBByteFast(v)
}

func linearToSRGBByteFast(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	v4096 := v * 4096.0
	k := linearToSRGB4K[int(v4096)]
	if v4096 >= linearToSRGBThresh4K[k] {
		k++
	}
	return k
}

func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
