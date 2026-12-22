package render3d

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// maxReadPixelsBytes bounds a single CPU readback allocation to prevent integer overflow or accidental OOM from huge regions.
	maxReadPixelsBytes uint64 = 256 << 20
	// readbackRowAlignBytes is the standard WebGPU / Metal / D3D11 staging buffer row alignment in bytes.
	readbackRowAlignBytes uint64 = 256
)

// ReadPixelsRegion selects a rectangular region, mipmap level, and array layer for [RenderTexture.ReadPixels], [RenderTexture.ReadPixelsFloat32], [RenderTexture.ReadPixelsAsync], and [RenderTexture.ReadPixelsFloat32Async].
//
// Zero Width or Height reads to the right or bottom edge of the selected mip level (from X or Y). The zero value reads the entire mip 0, layer 0 image.
type ReadPixelsRegion struct {
	X          int
	Y          int
	Width      int
	Height     int
	MipLevel   uint32
	ArrayLayer uint32
}

type resolvedReadPixelsRegion struct {
	gpuRegion gpu.TextureRegion
	width     int
	height    int
}

func (rt *RenderTexture) resolveReadPixelsRegion(region ReadPixelsRegion) (resolvedReadPixelsRegion, error) {
	if rt == nil || !rt.Valid() {
		return resolvedReadPixelsRegion{}, fmt.Errorf("%w: render texture is not valid", ErrInvalidRenderTexture)
	}
	if rt.depthOnly || rt.Texture() == nil {
		return resolvedReadPixelsRegion{}, fmt.Errorf("%w: cannot read color pixels from a depth-only render texture", ErrInvalidRenderTexture)
	}
	if region.MipLevel >= rt.mipLevels {
		return resolvedReadPixelsRegion{}, fmt.Errorf("%w: readback mip level %d out of range [0, %d)", ErrInvalidRenderTexture, region.MipLevel, rt.mipLevels)
	}
	if region.ArrayLayer >= rt.layers {
		return resolvedReadPixelsRegion{}, fmt.Errorf("%w: readback array layer %d out of range [0, %d)", ErrInvalidRenderTexture, region.ArrayLayer, rt.layers)
	}
	mipW, mipH := gpu.MipSize(rt.width, rt.height, region.MipLevel)
	if region.X < 0 || region.Y < 0 {
		return resolvedReadPixelsRegion{}, fmt.Errorf("%w: readback origin (%d, %d) must be non-negative", ErrInvalidRenderTexture, region.X, region.Y)
	}
	if region.Width < 0 || region.Height < 0 {
		return resolvedReadPixelsRegion{}, fmt.Errorf("%w: readback size %dx%d must be non-negative", ErrInvalidRenderTexture, region.Width, region.Height)
	}
	if uint64(region.X) >= uint64(mipW) || uint64(region.Y) >= uint64(mipH) {
		return resolvedReadPixelsRegion{}, fmt.Errorf("%w: readback origin (%d, %d) outside %dx%d mip %d", ErrInvalidRenderTexture, region.X, region.Y, mipW, mipH, region.MipLevel)
	}
	w := region.Width
	if w == 0 {
		w = int(mipW) - region.X
	}
	h := region.Height
	if h == 0 {
		h = int(mipH) - region.Y
	}
	if w <= 0 || h <= 0 || uint64(w) > uint64(mipW)-uint64(region.X) || uint64(h) > uint64(mipH)-uint64(region.Y) {
		return resolvedReadPixelsRegion{}, fmt.Errorf("%w: readback rect (%d, %d, %dx%d) exceeds %dx%d mip %d", ErrInvalidRenderTexture, region.X, region.Y, w, h, mipW, mipH, region.MipLevel)
	}
	return resolvedReadPixelsRegion{
		gpuRegion: gpu.TextureRegion{
			MipLevel:   region.MipLevel,
			ArrayLayer: region.ArrayLayer,
			X:          uint32(region.X),
			Y:          uint32(region.Y),
			Width:      uint32(w),
			Height:     uint32(h),
		},
		width:  w,
		height: h,
	}, nil
}

func selectReadPixelsRegion(regions []ReadPixelsRegion) (ReadPixelsRegion, error) {
	switch len(regions) {
	case 0:
		return ReadPixelsRegion{}, nil
	case 1:
		return regions[0], nil
	default:
		return ReadPixelsRegion{}, fmt.Errorf("%w: expected at most one ReadPixelsRegion, got %d", ErrInvalidRenderTexture, len(regions))
	}
}

func checkReadbackAllocBytes(w, h int, bytesPerPixel uint64) error {
	if w <= 0 || h <= 0 || bytesPerPixel == 0 {
		return fmt.Errorf("%w: invalid readback size %dx%d", ErrInvalidRenderTexture, w, h)
	}
	uw, uh := uint64(w), uint64(h)
	if uw > maxReadPixelsBytes/bytesPerPixel {
		return fmt.Errorf("%w: readback %dx%d exceeds maximum allocation size", ErrInvalidRenderTexture, w, h)
	}
	rowBytes := uw * bytesPerPixel
	if uh > maxReadPixelsBytes/rowBytes {
		return fmt.Errorf("%w: readback %dx%d exceeds maximum allocation size", ErrInvalidRenderTexture, w, h)
	}
	return nil
}

// ReadPixelsAsync asynchronously reads the requested region (or the full mip 0, layer 0 image when region is zero) of rt's sampleable color texture back to CPU memory and invokes fn with a tightly packed straight-alpha RGBA8 [*image.NRGBA].
//
// On a non-pipelined [gpu.SoftwareRenderer], fn runs inline before ReadPixelsAsync returns; on a pipelined software renderer, [gpu.HardwareRenderer], or live [gpu.View], fn runs once the GPU completes the readback (after WaitIdle or on the engine goroutine). Validation errors invoke fn immediately with a nil image. Floating-point formats are clamped to [0, 1] and quantized to 8-bit; use [RenderTexture.ReadPixelsFloat32Async] to preserve unclamped HDR values.
func (rt *RenderTexture) ReadPixelsAsync(dev *gpu.Device, region ReadPixelsRegion, fn func(*image.NRGBA, error)) {
	if fn == nil {
		return
	}
	if dev == nil || dev.IsLost() {
		fn(nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"})
		return
	}
	resolved, err := rt.resolveReadPixelsRegion(region)
	if err != nil {
		fn(nil, err)
		return
	}
	if err := checkReadbackAllocBytes(resolved.width, resolved.height, 4); err != nil {
		fn(nil, err)
		return
	}
	format := rt.colorFormat
	tex := rt.Texture()
	dev.ReadTexture(tex, resolved.gpuRegion, func(raw []byte, readErr error) {
		if readErr != nil {
			fn(nil, readErr)
			return
		}
		img, decErr := decodeReadbackNRGBA(raw, resolved.width, resolved.height, format)
		fn(img, decErr)
	})
}

// ReadPixels reads the full color image (or an optional sub-rectangle / mip / array layer specified by region) synchronously into a straight-alpha RGBA8 [*image.NRGBA].
//
// ReadPixels succeeds synchronously on devices whose [gpu.Device.ReadTexture] delivers inline (such as the default non-pipelined [gpu.SoftwareRenderer]). On asynchronous devices (pipelined renderers, [gpu.HardwareRenderer], or live [gpu.View]), it returns an error wrapping [ErrInvalidRenderTexture] directing callers to [RenderTexture.ReadPixelsAsync].
func (rt *RenderTexture) ReadPixels(dev *gpu.Device, region ...ReadPixelsRegion) (*image.NRGBA, error) {
	reg, err := selectReadPixelsRegion(region)
	if err != nil {
		return nil, err
	}
	state := &syncReadbackState[*image.NRGBA]{}
	rt.ReadPixelsAsync(dev, reg, func(img *image.NRGBA, readErr error) {
		state.mu.Lock()
		state.val = img
		state.err = readErr
		state.done = true
		state.mu.Unlock()
	})
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.done {
		return nil, fmt.Errorf("%w: pixel readback did not complete synchronously; use ReadPixelsAsync on asynchronous GPU devices", ErrInvalidRenderTexture)
	}
	return state.val, state.err
}

// ReadPixelsFloat32Async asynchronously reads the requested region of rt's sampleable color texture back to CPU memory and invokes fn with tightly packed linear RGBA float32 pixels (4 floats per pixel, top row first).
//
// Floating-point targets ([gpu.FormatRGBA16Float], [gpu.FormatRGBA32Float], [gpu.FormatR32Float], [gpu.FormatRG11B10Float]) preserve unclamped HDR and negative values verbatim; sRGB targets ([gpu.FormatRGBA8UnormSRGB], [gpu.FormatBGRA8UnormSRGB]) decode RGB to linear light while keeping alpha linear; linear unorm formats decode each channel into [0, 1].
func (rt *RenderTexture) ReadPixelsFloat32Async(dev *gpu.Device, region ReadPixelsRegion, fn func(pixels []float32, width, height int, err error)) {
	if fn == nil {
		return
	}
	if dev == nil || dev.IsLost() {
		fn(nil, 0, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"})
		return
	}
	resolved, err := rt.resolveReadPixelsRegion(region)
	if err != nil {
		fn(nil, 0, 0, err)
		return
	}
	if err := checkReadbackAllocBytes(resolved.width, resolved.height, 16); err != nil {
		fn(nil, 0, 0, err)
		return
	}
	format := rt.colorFormat
	tex := rt.Texture()
	dev.ReadTexture(tex, resolved.gpuRegion, func(raw []byte, readErr error) {
		if readErr != nil {
			fn(nil, 0, 0, readErr)
			return
		}
		pix, decErr := decodeReadbackFloat32(raw, resolved.width, resolved.height, format)
		if decErr != nil {
			fn(nil, 0, 0, decErr)
			return
		}
		fn(pix, resolved.width, resolved.height, nil)
	})
}

// ReadPixelsFloat32 reads the full color image (or an optional sub-rectangle / mip / array layer specified by region) synchronously into tightly packed RGBA float32 pixels (len == width*height*4, top row first), preserving unclamped HDR values on floating-point targets.
//
// Like [RenderTexture.ReadPixels], it requires inline readback completion and returns an error wrapping [ErrInvalidRenderTexture] on asynchronous devices where [RenderTexture.ReadPixelsFloat32Async] should be used instead.
func (rt *RenderTexture) ReadPixelsFloat32(dev *gpu.Device, region ...ReadPixelsRegion) (pixels []float32, width, height int, err error) {
	reg, err := selectReadPixelsRegion(region)
	if err != nil {
		return nil, 0, 0, err
	}
	type floatResult struct {
		pix []float32
		w   int
		h   int
	}
	state := &syncReadbackState[floatResult]{}
	rt.ReadPixelsFloat32Async(dev, reg, func(pix []float32, w, h int, readErr error) {
		state.mu.Lock()
		state.val = floatResult{pix: pix, w: w, h: h}
		state.err = readErr
		state.done = true
		state.mu.Unlock()
	})
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.done {
		return nil, 0, 0, fmt.Errorf("%w: float32 pixel readback did not complete synchronously; use ReadPixelsFloat32Async on asynchronous GPU devices", ErrInvalidRenderTexture)
	}
	return state.val.pix, state.val.w, state.val.h, state.err
}

type syncReadbackState[T any] struct {
	mu   sync.Mutex
	val  T
	err  error
	done bool
}

// readbackFormatLayout determines the source bytes-per-pixel and row stride of raw readback bytes returned by [gpu.Device.ReadTexture] or staging buffer copies (including 256-byte row-aligned buffers).
func readbackFormatLayout(rawLen int, width, height int, format gpu.TextureFormat) (bpp int, rowStride int, err error) {
	if width <= 0 || height <= 0 {
		return 0, 0, fmt.Errorf("%w: invalid readback dimensions %dx%d", ErrInvalidRenderTexture, width, height)
	}
	switch format {
	case gpu.FormatRGBA16Float:
		bpp = 8
	case gpu.FormatRGBA32Float:
		bpp = 16
	case gpu.FormatR32Float, gpu.FormatRG11B10Float, gpu.FormatRGB10A2Unorm,
		gpu.FormatRGBA8Unorm, gpu.FormatRGBA8UnormSRGB,
		gpu.FormatBGRA8Unorm, gpu.FormatBGRA8UnormSRGB:
		bpp = 4
	case gpu.FormatR8Unorm:
		// NSGo backends return either tightly packed 4-byte RGBA (software/OpenGL) or 1-byte R (D3D11 / 256-byte padded staging).
		if uint64(rawLen) == uint64(width)*uint64(height)*4 {
			bpp = 4
		} else {
			bpp = 1
		}
	case gpu.FormatRG8Unorm:
		// NSGo backends return either tightly packed 4-byte RGBA (software/OpenGL) or 2-byte RG (D3D11 / 256-byte padded staging).
		if uint64(rawLen) == uint64(width)*uint64(height)*4 {
			bpp = 4
		} else {
			bpp = 2
		}
	default:
		return 0, 0, fmt.Errorf("%w: unsupported readback color format %s", ErrInvalidRenderTexture, format)
	}
	stride, ok := resolveReadbackRowStride(rawLen, width, height, bpp)
	if !ok {
		need := uint64(width) * uint64(height) * uint64(bpp)
		return 0, 0, fmt.Errorf("%w: readback returned %d bytes for %dx%d %s, need %d (or 256-byte row-aligned)", ErrInvalidRenderTexture, rawLen, width, height, format, need)
	}
	return bpp, stride, nil
}

func resolveReadbackRowStride(rawLen, width, height, bpp int) (int, bool) {
	if rawLen <= 0 || width <= 0 || height <= 0 || bpp <= 0 {
		return 0, false
	}
	minRow := uint64(width) * uint64(bpp)
	avail := uint64(rawLen)
	aligned := alignUpUint64(minRow, readbackRowAlignBytes)
	if height == 1 {
		if avail == minRow {
			return int(minRow), true
		}
		if avail == aligned || (avail >= minRow && avail%readbackRowAlignBytes == 0) {
			return int(avail), true
		}
		return 0, false
	}
	tight := minRow * uint64(height)
	if avail == tight {
		return int(minRow), true
	}
	if aligned > minRow {
		if avail == aligned*uint64(height) || avail == aligned*uint64(height-1)+minRow {
			return int(aligned), true
		}
	}
	if avail > tight && avail%uint64(height) == 0 {
		cand := avail / uint64(height)
		if cand >= minRow && cand%readbackRowAlignBytes == 0 {
			return int(cand), true
		}
	}
	return 0, false
}

func alignUpUint64(v, align uint64) uint64 {
	if align == 0 {
		return v
	}
	rem := v % align
	if rem == 0 {
		return v
	}
	return v + (align - rem)
}

func decodeReadbackNRGBA(raw []byte, width, height int, format gpu.TextureFormat) (*image.NRGBA, error) {
	if err := checkReadbackAllocBytes(width, height, 4); err != nil {
		return nil, err
	}
	bpp, rowStride, err := readbackFormatLayout(len(raw), width, height, format)
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		srcRow := y * rowStride
		dstRow := y * img.Stride
		switch format {
		case gpu.FormatRGBA8Unorm, gpu.FormatRGBA8UnormSRGB, gpu.FormatBGRA8Unorm, gpu.FormatBGRA8UnormSRGB:
			// NSGo ReadTexture returns R, G, B, A bytes for both RGBA8 and BGRA8 formats.
			copy(img.Pix[dstRow:dstRow+width*4], raw[srcRow:srcRow+width*4])
		case gpu.FormatR8Unorm:
			if bpp == 4 {
				copy(img.Pix[dstRow:dstRow+width*4], raw[srcRow:srcRow+width*4])
			} else {
				for x := range width {
					d := dstRow + x*4
					img.Pix[d+0] = raw[srcRow+x]
					img.Pix[d+1] = 0
					img.Pix[d+2] = 0
					img.Pix[d+3] = 255
				}
			}
		case gpu.FormatRG8Unorm:
			if bpp == 4 {
				copy(img.Pix[dstRow:dstRow+width*4], raw[srcRow:srcRow+width*4])
			} else {
				for x := range width {
					s := srcRow + x*2
					d := dstRow + x*4
					img.Pix[d+0] = raw[s+0]
					img.Pix[d+1] = raw[s+1]
					img.Pix[d+2] = 0
					img.Pix[d+3] = 255
				}
			}
		case gpu.FormatRGBA16Float:
			for x := range width {
				s := srcRow + x*8
				d := dstRow + x*4
				img.Pix[d+0] = readbackFloatToByte(HalfToFloat32(binary.LittleEndian.Uint16(raw[s+0:])))
				img.Pix[d+1] = readbackFloatToByte(HalfToFloat32(binary.LittleEndian.Uint16(raw[s+2:])))
				img.Pix[d+2] = readbackFloatToByte(HalfToFloat32(binary.LittleEndian.Uint16(raw[s+4:])))
				img.Pix[d+3] = readbackFloatToByte(HalfToFloat32(binary.LittleEndian.Uint16(raw[s+6:])))
			}
		case gpu.FormatRGBA32Float:
			for x := range width {
				s := srcRow + x*16
				d := dstRow + x*4
				img.Pix[d+0] = readbackFloatToByte(math.Float32frombits(binary.LittleEndian.Uint32(raw[s+0:])))
				img.Pix[d+1] = readbackFloatToByte(math.Float32frombits(binary.LittleEndian.Uint32(raw[s+4:])))
				img.Pix[d+2] = readbackFloatToByte(math.Float32frombits(binary.LittleEndian.Uint32(raw[s+8:])))
				img.Pix[d+3] = readbackFloatToByte(math.Float32frombits(binary.LittleEndian.Uint32(raw[s+12:])))
			}
		case gpu.FormatR32Float:
			for x := range width {
				s := srcRow + x*4
				d := dstRow + x*4
				img.Pix[d+0] = readbackFloatToByte(math.Float32frombits(binary.LittleEndian.Uint32(raw[s:])))
				img.Pix[d+1] = 0
				img.Pix[d+2] = 0
				img.Pix[d+3] = 255
			}
		case gpu.FormatRG11B10Float:
			for x := range width {
				s := srcRow + x*4
				d := dstRow + x*4
				v := binary.LittleEndian.Uint32(raw[s:])
				img.Pix[d+0] = readbackFloatToByte(decodeUnsignedSmallFloat(v&0x7ff, 6))
				img.Pix[d+1] = readbackFloatToByte(decodeUnsignedSmallFloat((v>>11)&0x7ff, 6))
				img.Pix[d+2] = readbackFloatToByte(decodeUnsignedSmallFloat(v>>22, 5))
				img.Pix[d+3] = 255
			}
		case gpu.FormatRGB10A2Unorm:
			for x := range width {
				s := srcRow + x*4
				d := dstRow + x*4
				v := binary.LittleEndian.Uint32(raw[s:])
				img.Pix[d+0] = readbackFloatToByte(float32(v&0x3ff) / 1023.0)
				img.Pix[d+1] = readbackFloatToByte(float32((v>>10)&0x3ff) / 1023.0)
				img.Pix[d+2] = readbackFloatToByte(float32((v>>20)&0x3ff) / 1023.0)
				img.Pix[d+3] = readbackFloatToByte(float32(v>>30) / 3.0)
			}
		}
	}
	return img, nil
}

func decodeReadbackFloat32(raw []byte, width, height int, format gpu.TextureFormat) ([]float32, error) {
	if err := checkReadbackAllocBytes(width, height, 16); err != nil {
		return nil, err
	}
	bpp, rowStride, err := readbackFormatLayout(len(raw), width, height, format)
	if err != nil {
		return nil, err
	}
	if format.IsSRGB() {
		ensureSRGBLUTs()
	}
	out := make([]float32, width*height*4)
	for y := range height {
		srcRow := y * rowStride
		dstRow := y * width * 4
		switch format {
		case gpu.FormatRGBA8Unorm, gpu.FormatBGRA8Unorm:
			for x := range width {
				s := srcRow + x*4
				d := dstRow + x*4
				out[d+0] = float32(raw[s+0]) / 255.0
				out[d+1] = float32(raw[s+1]) / 255.0
				out[d+2] = float32(raw[s+2]) / 255.0
				out[d+3] = float32(raw[s+3]) / 255.0
			}
		case gpu.FormatRGBA8UnormSRGB, gpu.FormatBGRA8UnormSRGB:
			for x := range width {
				s := srcRow + x*4
				d := dstRow + x*4
				out[d+0] = float32(srgbToLinearLUT[raw[s+0]])
				out[d+1] = float32(srgbToLinearLUT[raw[s+1]])
				out[d+2] = float32(srgbToLinearLUT[raw[s+2]])
				out[d+3] = float32(raw[s+3]) / 255.0
			}
		case gpu.FormatR8Unorm:
			if bpp == 4 {
				for x := range width {
					s := srcRow + x*4
					d := dstRow + x*4
					out[d+0] = float32(raw[s+0]) / 255.0
					out[d+1] = float32(raw[s+1]) / 255.0
					out[d+2] = float32(raw[s+2]) / 255.0
					out[d+3] = float32(raw[s+3]) / 255.0
				}
			} else {
				for x := range width {
					d := dstRow + x*4
					out[d+0] = float32(raw[srcRow+x]) / 255.0
					out[d+1] = 0
					out[d+2] = 0
					out[d+3] = 1
				}
			}
		case gpu.FormatRG8Unorm:
			if bpp == 4 {
				for x := range width {
					s := srcRow + x*4
					d := dstRow + x*4
					out[d+0] = float32(raw[s+0]) / 255.0
					out[d+1] = float32(raw[s+1]) / 255.0
					out[d+2] = float32(raw[s+2]) / 255.0
					out[d+3] = float32(raw[s+3]) / 255.0
				}
			} else {
				for x := range width {
					s := srcRow + x*2
					d := dstRow + x*4
					out[d+0] = float32(raw[s+0]) / 255.0
					out[d+1] = float32(raw[s+1]) / 255.0
					out[d+2] = 0
					out[d+3] = 1
				}
			}
		case gpu.FormatRGBA16Float:
			for x := range width {
				s := srcRow + x*8
				d := dstRow + x*4
				out[d+0] = HalfToFloat32(binary.LittleEndian.Uint16(raw[s+0:]))
				out[d+1] = HalfToFloat32(binary.LittleEndian.Uint16(raw[s+2:]))
				out[d+2] = HalfToFloat32(binary.LittleEndian.Uint16(raw[s+4:]))
				out[d+3] = HalfToFloat32(binary.LittleEndian.Uint16(raw[s+6:]))
			}
		case gpu.FormatRGBA32Float:
			for x := range width {
				s := srcRow + x*16
				d := dstRow + x*4
				out[d+0] = math.Float32frombits(binary.LittleEndian.Uint32(raw[s+0:]))
				out[d+1] = math.Float32frombits(binary.LittleEndian.Uint32(raw[s+4:]))
				out[d+2] = math.Float32frombits(binary.LittleEndian.Uint32(raw[s+8:]))
				out[d+3] = math.Float32frombits(binary.LittleEndian.Uint32(raw[s+12:]))
			}
		case gpu.FormatR32Float:
			for x := range width {
				s := srcRow + x*4
				d := dstRow + x*4
				out[d+0] = math.Float32frombits(binary.LittleEndian.Uint32(raw[s:]))
				out[d+1] = 0
				out[d+2] = 0
				out[d+3] = 1
			}
		case gpu.FormatRG11B10Float:
			for x := range width {
				s := srcRow + x*4
				d := dstRow + x*4
				v := binary.LittleEndian.Uint32(raw[s:])
				out[d+0] = decodeUnsignedSmallFloat(v&0x7ff, 6)
				out[d+1] = decodeUnsignedSmallFloat((v>>11)&0x7ff, 6)
				out[d+2] = decodeUnsignedSmallFloat(v>>22, 5)
				out[d+3] = 1
			}
		case gpu.FormatRGB10A2Unorm:
			for x := range width {
				s := srcRow + x*4
				d := dstRow + x*4
				v := binary.LittleEndian.Uint32(raw[s:])
				out[d+0] = float32(v&0x3ff) / 1023.0
				out[d+1] = float32((v>>10)&0x3ff) / 1023.0
				out[d+2] = float32((v>>20)&0x3ff) / 1023.0
				out[d+3] = float32(v>>30) / 3.0
			}
		}
	}
	return out, nil
}

func readbackFloatToByte(v float32) uint8 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(float64(v) * 255.0))
}

func decodeUnsignedSmallFloat(v uint32, mantBits uint) float32 {
	exp := int(v >> mantBits)
	mant := v & ((1 << mantBits) - 1)
	if exp == 0 {
		if mant == 0 {
			return 0
		}
		return float32(math.Ldexp(float64(mant)/float64(uint32(1)<<mantBits), -14))
	}
	if exp == 31 {
		if mant == 0 {
			return float32(math.Inf(1))
		}
		return float32(math.NaN())
	}
	return float32(math.Ldexp(1.0+float64(mant)/float64(uint32(1)<<mantBits), exp-15))
}
