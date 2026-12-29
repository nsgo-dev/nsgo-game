package render3d

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo/gpu"
)

// TexturePrecision selects how many bits per channel [UploadTexture] and [Uploader.QueueTexture] keep from an image. It does not affect [UploadTexturePixels], whose [PixelBuffer] names its own format.
//
// Only 16-bit images ([*image.NRGBA64], [*image.RGBA64], [*image.Gray16]) and [*FloatImage] carry more than 8 bits; every other image uploads as RGBA8 at any precision. A Gray16 image keeps its value in the red channel ((v, 0, 0, 1) when sampled), as an R32Float texture does.
type TexturePrecision uint8

const (
	// TexturePrecision8 converts every image to straight-alpha RGBA8 ([PixelBufferFromImageRGBA8]), 256 levels per channel in [0, 1]. It is the zero value.
	TexturePrecision8 TexturePrecision = iota
	// TexturePrecisionHalf uploads 16-bit and float images as [gpu.FormatRGBA16Float]: 11 significant bits per channel and signed values up to 65504 in magnitude, the same on every backend.
	TexturePrecisionHalf
	// TexturePrecisionFloat uploads 16-bit and float images at full precision ([PixelBufferFromImage]): [gpu.FormatRGBA32Float], or [gpu.FormatR32Float] for a Gray16 image, on devices that support them, and [gpu.FormatRGBA16Float] elsewhere ([GPUTexture.RequestedFormat] reports the fallback).
	TexturePrecisionFloat
)

// String returns "8", "half" or "float", or a numbered placeholder for an unknown precision.
func (p TexturePrecision) String() string {
	switch p {
	case TexturePrecision8:
		return "8"
	case TexturePrecisionHalf:
		return "half"
	case TexturePrecisionFloat:
		return "float"
	default:
		return fmt.Sprintf("TexturePrecision(%d)", uint8(p))
	}
}

// Valid reports whether p is one of the declared precisions.
func (p TexturePrecision) Valid() bool {
	return p <= TexturePrecisionFloat
}

// FloatImage is an in-memory image of straight-alpha RGBA float32 samples that keeps values below 0 and above 1, such as an OpenEXR data texture from [DecodeEXRImage]. [PixelBufferFromImage] copies it into a [gpu.FormatRGBA32Float] [PixelBuffer] unchanged; as an [image.Image] it reports its colors clamped to [0, 1].
type FloatImage struct {
	// Pix holds the samples in R, G, B, A order: channel c of the pixel at (x, y) is Pix[(y-Rect.Min.Y)*Stride + (x-Rect.Min.X)*4 + c].
	Pix []float32
	// Stride is the distance in Pix, in samples, between vertically adjacent pixels.
	Stride int
	// Rect is the image's bounds.
	Rect image.Rectangle
}

// NewFloatImage returns a FloatImage with bounds r and every sample zero.
func NewFloatImage(r image.Rectangle) *FloatImage {
	w, h := r.Dx(), r.Dy()
	if w < 0 || h < 0 {
		w, h = 0, 0
	}
	return &FloatImage{Pix: make([]float32, 4*w*h), Stride: 4 * w, Rect: r}
}

// ColorModel returns [color.NRGBA64Model].
func (p *FloatImage) ColorModel() color.Model { return color.NRGBA64Model }

// Bounds returns p.Rect.
func (p *FloatImage) Bounds() image.Rectangle { return p.Rect }

// PixOffset returns the index in Pix of the red sample of the pixel at (x, y).
func (p *FloatImage) PixOffset(x, y int) int {
	return (y-p.Rect.Min.Y)*p.Stride + (x-p.Rect.Min.X)*4
}

// SubImage returns the part of p visible through r, sharing its samples.
func (p *FloatImage) SubImage(r image.Rectangle) image.Image {
	r = r.Intersect(p.Rect)
	if r.Empty() {
		return &FloatImage{}
	}
	i := p.PixOffset(r.Min.X, r.Min.Y)
	return &FloatImage{Pix: p.Pix[i:], Stride: p.Stride, Rect: r}
}

// At returns the pixel at (x, y) as a [color.NRGBA64] with every channel clamped to [0, 1], or transparent black outside the bounds.
func (p *FloatImage) At(x, y int) color.Color {
	if !(image.Point{X: x, Y: y}.In(p.Rect)) {
		return color.NRGBA64{}
	}
	i := p.PixOffset(x, y)
	s := p.Pix[i : i+4 : i+4]
	return color.NRGBA64{R: unitToUint16(s[0]), G: unitToUint16(s[1]), B: unitToUint16(s[2]), A: unitToUint16(s[3])}
}

func unitToUint16(v float32) uint16 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 0xffff
	}
	return uint16(math.Round(float64(v) * 0xffff))
}

// highPrecisionImage reports whether img carries more than 8 bits per channel that [PixelBufferFromImage] keeps.
func highPrecisionImage(img image.Image) bool {
	switch img.(type) {
	case *image.NRGBA64, *image.RGBA64, *image.Gray16, *FloatImage:
		return true
	}
	return false
}

// highPrecisionPixelBuffer converts a 16-bit image or a FloatImage into a tightly packed R32Float (Gray16) or RGBA32Float buffer holding every sample exactly; ok is false for any other image.
func highPrecisionPixelBuffer(img image.Image, bounds image.Rectangle) (buf PixelBuffer, ok bool) {
	w, h := bounds.Dx(), bounds.Dy()
	const inv = 1.0 / 0xffff
	switch src := img.(type) {
	case *image.Gray16:
		out := make([]byte, w*h*4)
		for y := range h {
			off := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			for x := range w {
				v := uint16(src.Pix[off+2*x])<<8 | uint16(src.Pix[off+2*x+1])
				binary.LittleEndian.PutUint32(out[(y*w+x)*4:], math.Float32bits(float32(float64(v)*inv)))
			}
		}
		return PixelBuffer{Width: w, Height: h, Stride: w * 4, Format: gpu.FormatR32Float, Pixels: out}, true
	case *image.NRGBA64:
		out := make([]byte, w*h*16)
		for y := range h {
			off := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			for i := range w * 4 {
				v := uint16(src.Pix[off+2*i])<<8 | uint16(src.Pix[off+2*i+1])
				binary.LittleEndian.PutUint32(out[(y*w*4+i)*4:], math.Float32bits(float32(float64(v)*inv)))
			}
		}
		return PixelBuffer{Width: w, Height: h, Stride: w * 16, Format: gpu.FormatRGBA32Float, Pixels: out}, true
	case *image.RGBA64:
		// Divide the premultiplied channels by alpha, as the RGBA8 path does, so both keep straight alpha.
		out := make([]byte, w*h*16)
		for y := range h {
			off := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			for x := range w {
				var c [4]float64
				for ch := range 4 {
					c[ch] = float64(uint16(src.Pix[off+8*x+2*ch])<<8 | uint16(src.Pix[off+8*x+2*ch+1]))
				}
				a := c[3]
				var px [4]float32
				switch a {
				case 0:
				case 0xffff:
					px = [4]float32{float32(c[0] * inv), float32(c[1] * inv), float32(c[2] * inv), 1}
				default:
					px = [4]float32{float32(min(1, c[0]/a)), float32(min(1, c[1]/a)), float32(min(1, c[2]/a)), float32(a * inv)}
				}
				d := (y*w + x) * 16
				for ch := range 4 {
					binary.LittleEndian.PutUint32(out[d+4*ch:], math.Float32bits(px[ch]))
				}
			}
		}
		return PixelBuffer{Width: w, Height: h, Stride: w * 16, Format: gpu.FormatRGBA32Float, Pixels: out}, true
	case *FloatImage:
		out := make([]byte, w*h*16)
		for y := range h {
			off := src.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			for i, v := range src.Pix[off : off+w*4] {
				binary.LittleEndian.PutUint32(out[(y*w*4+i)*4:], math.Float32bits(v))
			}
		}
		return PixelBuffer{Width: w, Height: h, Stride: w * 16, Format: gpu.FormatRGBA32Float, Pixels: out}, true
	}
	return PixelBuffer{}, false
}

// imagePixelBuffer converts img into the PixelBuffer [UploadTexture] uploads at precision p.
func imagePixelBuffer(img image.Image, p TexturePrecision) (PixelBuffer, error) {
	img, owned, err := unpackedOwned(img)
	if err != nil {
		return PixelBuffer{}, err
	}
	switch {
	case !p.Valid():
		return PixelBuffer{}, fmt.Errorf("%w: unknown texture precision %s", ErrInvalidTexture, p)
	case p == TexturePrecision8 || !highPrecisionImage(img):
		if owned {
			bounds, err := imageUploadBounds(img)
			if err != nil {
				return PixelBuffer{}, err
			}
			return pixelBufferRGBA8Into(nil, img, bounds, true), nil
		}
		return pixelBufferViewForUpload(img)
	}
	buf, err := PixelBufferFromImage(img)
	if err != nil || p == TexturePrecisionFloat {
		return buf, err
	}
	return convertPixelBuffer(buf, gpu.FormatRGBA16Float), nil
}

// precisionForFormat returns the TexturePrecision whose image conversion produces format.
func precisionForFormat(format gpu.TextureFormat) TexturePrecision {
	switch format {
	case gpu.FormatRGBA16Float:
		return TexturePrecisionHalf
	case gpu.FormatR32Float, gpu.FormatRGBA32Float:
		return TexturePrecisionFloat
	default:
		return TexturePrecision8
	}
}

// isFloatPixelFormat reports whether format is one of the floating-point [PixelBuffer] formats.
func isFloatPixelFormat(format gpu.TextureFormat) bool {
	switch format {
	case gpu.FormatRGBA16Float, gpu.FormatR32Float, gpu.FormatRGBA32Float:
		return true
	}
	return false
}

// samplerReadsFormat reports whether shaders on dev can read textures of format through a sampler, even a nearest one. [gpu.Device.SupportsFormat] is not enough: it is also true for 32-bit float formats that dev only reads with textureLoad.
func samplerReadsFormat(dev *gpu.Device, format gpu.TextureFormat) bool {
	return dev.SupportsFormatUsage(format, gpu.FormatUsageSampled|gpu.FormatUsageFilterable)
}

// deviceTextureFormat returns the format dev stores requested in: requested itself when a sampler can read it on dev or it is an 8-bit format, otherwise RGBA16Float, otherwise RGBA8Unorm.
func deviceTextureFormat(dev *gpu.Device, requested gpu.TextureFormat) gpu.TextureFormat {
	if !isFloatPixelFormat(requested) || samplerReadsFormat(dev, requested) {
		return requested
	}
	if dev.SupportsFormat(gpu.FormatRGBA16Float) {
		return gpu.FormatRGBA16Float
	}
	return gpu.FormatRGBA8Unorm
}

// pixelChannelsFloat returns buf's texels as tightly packed float32 samples: one per texel for R32Float and four otherwise. 8-bit channels map to [0, 1]; buf must be an RGBA8 (linear) or float format.
func pixelChannelsFloat(buf PixelBuffer) (vals []float32, channels int) {
	bpp := pixelBytesPerPixel(buf.Format)
	channels = 4
	if buf.Format == gpu.FormatR32Float {
		channels = 1
	}
	w, h := buf.Width, buf.Height
	stride := buf.Stride
	if stride == 0 {
		stride = w * bpp
	}
	vals = make([]float32, w*h*channels)
	for y := range h {
		row := buf.Pixels[y*stride : y*stride+w*bpp]
		dst := vals[y*w*channels : (y+1)*w*channels]
		switch buf.Format {
		case gpu.FormatRGBA16Float:
			for i := range dst {
				dst[i] = HalfToFloat32(binary.LittleEndian.Uint16(row[2*i:]))
			}
		case gpu.FormatR32Float, gpu.FormatRGBA32Float:
			for i := range dst {
				dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(row[4*i:]))
			}
		default:
			for i := range dst {
				dst[i] = float32(row[i]) / 255
			}
		}
	}
	return vals, channels
}

// encodePixelChannels encodes tightly packed float32 samples (channels per texel) as format's bytes. A one-channel source fills an RGBA format as (r, 0, 0, 1), which is how the GPU samples R32Float; an RGBA source fills R32Float from its red channel. RGBA8Unorm clamps each sample to [0, 1].
func encodePixelChannels(vals []float32, channels int, format gpu.TextureFormat) []byte {
	n := len(vals) / channels
	bpp := pixelBytesPerPixel(format)
	out := make([]byte, n*bpp)
	for i := range n {
		var c [4]float32
		if channels == 1 {
			c = [4]float32{vals[i], 0, 0, 1}
		} else {
			copy(c[:], vals[i*4:i*4+4])
		}
		d := out[i*bpp : (i+1)*bpp]
		switch format {
		case gpu.FormatRGBA16Float:
			for ch := range 4 {
				binary.LittleEndian.PutUint16(d[2*ch:], float32ToFloat16(c[ch]))
			}
		case gpu.FormatR32Float:
			binary.LittleEndian.PutUint32(d, math.Float32bits(c[0]))
		case gpu.FormatRGBA32Float:
			for ch := range 4 {
				binary.LittleEndian.PutUint32(d[4*ch:], math.Float32bits(c[ch]))
			}
		default:
			for ch := range 4 {
				d[ch] = floatToByte(float64(c[ch]))
			}
		}
	}
	return out
}

// convertPixelBuffer returns buf's texels re-encoded, tightly packed, as format (RGBA16Float, R32Float, RGBA32Float or RGBA8Unorm).
func convertPixelBuffer(buf PixelBuffer, format gpu.TextureFormat) PixelBuffer {
	vals, channels := pixelChannelsFloat(buf)
	return PixelBuffer{
		Width:  buf.Width,
		Height: buf.Height,
		Stride: buf.Width * pixelBytesPerPixel(format),
		Format: format,
		Pixels: encodePixelChannels(vals, channels, format),
	}
}

// floatTextureLevels returns the tightly packed bytes of each of mipLevels levels of the float buffer buf encoded as format, the levels after the first box-filtered from it in float.
func floatTextureLevels(buf PixelBuffer, format gpu.TextureFormat, mipLevels uint32) [][]byte {
	levels := make([][]byte, 0, max(1, mipLevels))
	if buf.Format == format {
		bpp := pixelBytesPerPixel(format)
		stride := buf.Stride
		if stride == 0 {
			stride = buf.Width * bpp
		}
		levels = append(levels, packPixelRows(buf.Pixels, buf.Width, buf.Height, bpp, stride))
		if mipLevels <= 1 {
			return levels
		}
	}
	vals, channels := pixelChannelsFloat(buf)
	if len(levels) == 0 {
		levels = append(levels, encodePixelChannels(vals, channels, format))
	}
	w, h := buf.Width, buf.Height
	for lvl := uint32(1); lvl < mipLevels; lvl++ {
		nw, nh := max(1, w>>1), max(1, h>>1)
		vals = downsampleFloatBox(vals, w, h, nw, nh, channels)
		w, h = nw, nh
		levels = append(levels, encodePixelChannels(vals, channels, format))
	}
	return levels
}

// downsampleFloatBox downsamples tightly packed float32 samples (channels per texel) from srcW x srcH to dstW x dstH with the area-weighted box filter [downsamplePixelsBox] uses for 8-bit data.
func downsampleFloatBox(src []float32, srcW, srcH, dstW, dstH, channels int) []float32 {
	dst := make([]float32, dstW*dstH*channels)
	if srcW == dstW*2 && srcH == dstH*2 {
		srcRow := srcW * channels
		dstRow := dstW * channels
		switch channels {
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
					d[0] = float32((float64(r0[0]) + float64(r0[4]) + float64(r1[0]) + float64(r1[4])) * 0.25)
					d[1] = float32((float64(r0[1]) + float64(r0[5]) + float64(r1[1]) + float64(r1[5])) * 0.25)
					d[2] = float32((float64(r0[2]) + float64(r0[6]) + float64(r1[2]) + float64(r1[6])) * 0.25)
					d[3] = float32((float64(r0[3]) + float64(r0[7]) + float64(r1[3]) + float64(r1[7])) * 0.25)
					r0 = r0[8:]
					r1 = r1[8:]
					d = d[4:]
				}
			}
			return dst
		case 1:
			for dy := range dstH {
				sy0 := dy * 2 * srcRow
				r0 := src[sy0 : sy0+srcRow : sy0+srcRow]
				r1 := src[sy0+srcRow : sy0+2*srcRow : sy0+2*srcRow]
				dOff := dy * dstRow
				d := dst[dOff : dOff+dstRow : dOff+dstRow]
				for dx := range dstW {
					sx := dx * 2
					d[dx] = float32((float64(r0[sx]) + float64(r0[sx+1]) + float64(r1[sx]) + float64(r1[sx+1])) * 0.25)
				}
			}
			return dst
		}
	}
	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)
	for dy := range dstH {
		sy0 := float64(dy) * scaleY
		sy1 := float64(dy+1) * scaleY
		iy0 := int(math.Floor(sy0))
		iy1 := min(srcH-1, int(math.Ceil(sy1))-1)
		for dx := range dstW {
			sx0 := float64(dx) * scaleX
			sx1 := float64(dx+1) * scaleX
			ix0 := int(math.Floor(sx0))
			ix1 := min(srcW-1, int(math.Ceil(sx1))-1)
			var sum [4]float64
			var sumW float64
			for sy := iy0; sy <= iy1; sy++ {
				wy := min(float64(sy+1), sy1) - max(float64(sy), sy0)
				if wy <= 0 {
					continue
				}
				for sx := ix0; sx <= ix1; sx++ {
					wx := min(float64(sx+1), sx1) - max(float64(sx), sx0)
					if wx <= 0 {
						continue
					}
					wgt := wx * wy
					off := (sy*srcW + sx) * channels
					for ch := range channels {
						sum[ch] += float64(src[off+ch]) * wgt
					}
					sumW += wgt
				}
			}
			if sumW <= 0 {
				continue
			}
			out := (dy*dstW + dx) * channels
			for ch := range channels {
				dst[out+ch] = float32(sum[ch] / sumW)
			}
		}
	}
	return dst
}
