// Package texseam is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package texseam checks and repairs image seams and derives tangent-space maps
// for textures used by the game renderer.
package texseam

import (
	"image"
	"image/color"
	"math"
	"math/bits"
	"sync"
)

// DefaultThreshold is the wrap-edge to interior difference ratio at or below which Check reports a seamless tile.
const DefaultThreshold = 1.3

var grayYToFloat = func() (t [256]float64) {
	for i := range t {
		y := float64(uint32(i) * 257)
		t[i] = (0.299*y + 0.587*y + 0.114*y) / 65535
	}
	return t
}()

type boxBlurScratch struct {
	tmp    []int
	colSum []int
}

var boxBlurScratchPool = sync.Pool{
	New: func() any { return new(boxBlurScratch) },
}

// SeamReport contains the wrap-edge and interior differences for both axes.
// Ratios at or below Threshold pass the tiling check.
type SeamReport struct {
	WrapXRatio float64
	WrapYRatio float64
	InteriorX  float64
	InteriorY  float64
	Threshold  float64
	Pass       bool
}

// Check measures the left/right and top/bottom wrap seams using the default
// threshold. Differences are normalized to the mean difference of interior
// neighbors on the same axis.
func Check(img image.Image) SeamReport {
	return CheckWithThreshold(img, DefaultThreshold)
}

// CheckWithThreshold is Check with an explicit ratio threshold.
func CheckWithThreshold(img image.Image, threshold float64) SeamReport {
	if threshold <= 0 || math.IsNaN(threshold) {
		threshold = DefaultThreshold
	}
	b := bounds(img)
	if b.Dx() < 2 || b.Dy() < 2 {
		return SeamReport{Threshold: threshold, Pass: true}
	}
	wrapX, interiorX, wrapY, interiorY := edgeDifferences(img, b)
	rx := ratio(wrapX, interiorX)
	ry := ratio(wrapY, interiorY)
	return SeamReport{WrapXRatio: rx, WrapYRatio: ry, InteriorX: interiorX, InteriorY: interiorY, Threshold: threshold, Pass: rx <= threshold && ry <= threshold}
}

func edgeDifferences(img image.Image, b image.Rectangle) (wrapX, interiorX, wrapY, interiorY float64) {
	w, h := b.Dx(), b.Dy()
	switch src := img.(type) {
	case *image.RGBA:
		var wrapXSum, interiorXSum, wrapYSum, interiorYSum int64
		lastX := (w - 1) * 4
		intXEnd := (w - 2) * 4
		rowBytes := w * 4
		for y := 0; y < h; y++ {
			row := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			_ = row[rowBytes-1]
			wrapXSum += absDiffRGBA(row[0], row[1], row[2], row[3], row[lastX], row[lastX+1], row[lastX+2], row[lastX+3])
			r0, g0, b0, a0 := row[0], row[1], row[2], row[3]
			for off := 4; off <= intXEnd; off += 4 {
				r1, g1, b1, a1 := row[off], row[off+1], row[off+2], row[off+3]
				interiorXSum += absDiffRGBA(r0, g0, b0, a0, r1, g1, b1, a1)
				r0, g0, b0, a0 = r1, g1, b1, a1
			}
			if y+1 < h-1 {
				next := src.Pix[(y+1)*src.Stride : (y+1)*src.Stride+rowBytes]
				_ = next[rowBytes-1]
				for off := 0; off < rowBytes; off += 4 {
					interiorYSum += absDiffRGBA(row[off], row[off+1], row[off+2], row[off+3], next[off], next[off+1], next[off+2], next[off+3])
				}
			}
		}
		top := src.Pix[0:rowBytes]
		bot := src.Pix[(h-1)*src.Stride : (h-1)*src.Stride+rowBytes]
		_ = top[rowBytes-1]
		_ = bot[rowBytes-1]
		for off := 0; off < rowBytes; off += 4 {
			wrapYSum += absDiffRGBA(top[off], top[off+1], top[off+2], top[off+3], bot[off], bot[off+1], bot[off+2], bot[off+3])
		}
		wrapX = float64(wrapXSum) / float64(int64(h)*4*255)
		if w > 2 {
			interiorX = float64(interiorXSum) / float64(int64(h)*int64(w-2)*4*255)
		}
		wrapY = float64(wrapYSum) / float64(int64(w)*4*255)
		if h > 2 {
			interiorY = float64(interiorYSum) / float64(int64(w)*int64(h-2)*4*255)
		}
		return wrapX, interiorX, wrapY, interiorY

	case *image.NRGBA:
		var wrapXSum, interiorXSum, wrapYSum, interiorYSum int64
		lastX := (w - 1) * 4
		intXEnd := (w - 2) * 4
		rowBytes := w * 4
		for y := 0; y < h; y++ {
			row := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			wrapXSum += absDiffNRGBA(row[0], row[1], row[2], row[3], row[lastX], row[lastX+1], row[lastX+2], row[lastX+3])
			for off := 0; off < intXEnd; off += 4 {
				interiorXSum += absDiffNRGBA(row[off], row[off+1], row[off+2], row[off+3], row[off+4], row[off+5], row[off+6], row[off+7])
			}
			if y+1 < h-1 {
				next := src.Pix[(y+1)*src.Stride : (y+1)*src.Stride+rowBytes]
				for off := 0; off < rowBytes; off += 4 {
					interiorYSum += absDiffNRGBA(row[off], row[off+1], row[off+2], row[off+3], next[off], next[off+1], next[off+2], next[off+3])
				}
			}
		}
		top := src.Pix[0:rowBytes]
		bot := src.Pix[(h-1)*src.Stride : (h-1)*src.Stride+rowBytes]
		for off := 0; off < rowBytes; off += 4 {
			wrapYSum += absDiffNRGBA(top[off], top[off+1], top[off+2], top[off+3], bot[off], bot[off+1], bot[off+2], bot[off+3])
		}
		wrapX = float64(wrapXSum) / float64(int64(h)*4*65535)
		if w > 2 {
			interiorX = float64(interiorXSum) / float64(int64(h)*int64(w-2)*4*65535)
		}
		wrapY = float64(wrapYSum) / float64(int64(w)*4*65535)
		if h > 2 {
			interiorY = float64(interiorYSum) / float64(int64(w)*int64(h-2)*4*65535)
		}
		return wrapX, interiorX, wrapY, interiorY

	case *image.Gray:
		var wrapXSum, interiorXSum, wrapYSum, interiorYSum int64
		for y := 0; y < h; y++ {
			row := src.Pix[y*src.Stride : y*src.Stride+w]
			wrapXSum += absDiffByte(row[0], row[w-1])
			for x := 0; x+1 < w-1; x++ {
				interiorXSum += absDiffByte(row[x], row[x+1])
			}
			if y+1 < h-1 {
				next := src.Pix[(y+1)*src.Stride : (y+1)*src.Stride+w]
				for x := 0; x < w; x++ {
					interiorYSum += absDiffByte(row[x], next[x])
				}
			}
		}
		top := src.Pix[0:w]
		bot := src.Pix[(h-1)*src.Stride : (h-1)*src.Stride+w]
		for x := 0; x < w; x++ {
			wrapYSum += absDiffByte(top[x], bot[x])
		}
		wrapX = float64(3*wrapXSum) / float64(int64(h)*4*255)
		if w > 2 {
			interiorX = float64(3*interiorXSum) / float64(int64(h)*int64(w-2)*4*255)
		}
		wrapY = float64(3*wrapYSum) / float64(int64(w)*4*255)
		if h > 2 {
			interiorY = float64(3*interiorYSum) / float64(int64(w)*int64(h-2)*4*255)
		}
		return wrapX, interiorX, wrapY, interiorY
	}

	wrapX, interiorX = edgeDifference(img, b, true)
	wrapY, interiorY = edgeDifference(img, b, false)
	return wrapX, interiorX, wrapY, interiorY
}

func absDiffByte(a, b uint8) int64 {
	d := int64(a) - int64(b)
	if d < 0 {
		return -d
	}
	return d
}

func absDiffRGBA(r1, g1, b1, a1, r2, g2, b2, a2 uint8) int64 {
	return absDiffByte(r1, r2) + absDiffByte(g1, g2) + absDiffByte(b1, b2) + absDiffByte(a1, a2)
}

func absDiffNRGBA(r1, g1, b1, a1, r2, g2, b2, a2 uint8) int64 {
	if a1 == 255 && a2 == 255 {
		return absDiffRGBA(r1, g1, b1, a1, r2, g2, b2, a2) * 257
	}
	ar1, ag1, ab1, aa1 := nrgbaToRGBA16(r1, g1, b1, a1)
	ar2, ag2, ab2, aa2 := nrgbaToRGBA16(r2, g2, b2, a2)
	return absDiffInt64(ar1, ar2) + absDiffInt64(ag1, ag2) + absDiffInt64(ab1, ab2) + absDiffInt64(aa1, aa2)
}

func absDiffInt64(a, b int64) int64 {
	d := a - b
	if d < 0 {
		return -d
	}
	return d
}

func nrgbaToRGBA16(r, g, b, a uint8) (int64, int64, int64, int64) {
	if a == 255 {
		return int64(r) * 257, int64(g) * 257, int64(b) * 257, 65535
	}
	aa := uint32(a)
	return int64((uint32(r) * 257 * aa) / 0xff),
		int64((uint32(g) * 257 * aa) / 0xff),
		int64((uint32(b) * 257 * aa) / 0xff),
		int64(aa * 257)
}

func edgeDifference(img image.Image, b image.Rectangle, xAxis bool) (wrap, interior float64) {
	var wrapCount, interiorCount int
	if xAxis {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			wrap += pixelDifference(img.At(b.Min.X, y), img.At(b.Max.X-1, y))
			wrapCount++
			for x := b.Min.X; x+1 < b.Max.X-1; x++ {
				interior += pixelDifference(img.At(x, y), img.At(x+1, y))
				interiorCount++
			}
		}
	} else {
		for x := b.Min.X; x < b.Max.X; x++ {
			wrap += pixelDifference(img.At(x, b.Min.Y), img.At(x, b.Max.Y-1))
			wrapCount++
			for y := b.Min.Y; y+1 < b.Max.Y-1; y++ {
				interior += pixelDifference(img.At(x, y), img.At(x, y+1))
				interiorCount++
			}
		}
	}
	if wrapCount > 0 {
		wrap /= float64(wrapCount)
	}
	if interiorCount > 0 {
		interior /= float64(interiorCount)
	}
	return wrap, interior
}

func ratio(edge, interior float64) float64 {
	if interior <= 1e-12 {
		if edge <= 1e-12 {
			return 0
		}
		return math.Inf(1)
	}
	return edge / interior
}

func pixelDifference(a, b color.Color) float64 {
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return (math.Abs(float64(ar)-float64(br)) + math.Abs(float64(ag)-float64(bg)) + math.Abs(float64(ab)-float64(bb)) + math.Abs(float64(aa)-float64(ba))) / (4 * 65535)
}

// FixOptions controls seam repair. Band is the number of pixels over which
// each edge is blended toward the opposite edge. Zero uses roughly one eighth
// of the smaller dimension, capped at 16 pixels.
type FixOptions struct {
	Band int
}

// Fix repairs wrap seams by matching opposite edges and feathering the change
// into the image. It preserves the input dimensions and color-independent
// deterministic output.
func Fix(img image.Image, opts FixOptions) *image.RGBA {
	b := bounds(img)
	out := cloneRGBA(img, b)
	if b.Dx() < 2 || b.Dy() < 2 {
		return out
	}
	band := opts.Band
	if band <= 0 {
		band = b.Dx()
		if b.Dy() < band {
			band = b.Dy()
		}
		band /= 8
		if band < 1 {
			band = 1
		}
		if band > 16 {
			band = 16
		}
	}
	if band*2 >= b.Dx() {
		band = max(1, b.Dx()/2-1)
	}
	if band*2 >= b.Dy() {
		band = max(1, b.Dy()/2-1)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		left := out.RGBAAt(b.Min.X, y)
		right := out.RGBAAt(b.Max.X-1, y)
		match := average(left, right)
		for i := 0; i < band; i++ {
			alpha := cosineFade(i, band)
			out.SetRGBA(b.Min.X+i, y, blend(out.RGBAAt(b.Min.X+i, y), match, alpha))
			out.SetRGBA(b.Max.X-1-i, y, blend(out.RGBAAt(b.Max.X-1-i, y), match, alpha))
		}
	}
	for x := b.Min.X; x < b.Max.X; x++ {
		top := out.RGBAAt(x, b.Min.Y)
		bottom := out.RGBAAt(x, b.Max.Y-1)
		match := average(top, bottom)
		for i := 0; i < band; i++ {
			alpha := cosineFade(i, band)
			out.SetRGBA(x, b.Min.Y+i, blend(out.RGBAAt(x, b.Min.Y+i), match, alpha))
			out.SetRGBA(x, b.Max.Y-1-i, blend(out.RGBAAt(x, b.Max.Y-1-i), match, alpha))
		}
	}
	return out
}

// Merge keeps edited pixels only in a feathered vertical and horizontal band
// around the tile center. Pixels outside those bands remain byte-identical to
// original.
func Merge(original, edited image.Image, band int) *image.RGBA {
	b := bounds(original)
	out := cloneRGBA(original, b)
	if edited == nil || band <= 0 || b.Empty() {
		return out
	}
	editedBounds := edited.Bounds()
	centerX, centerY := b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dx, dy := abs(x-centerX), abs(y-centerY)
			alpha := math.Max(featherAlpha(dx, band), featherAlpha(dy, band))
			if alpha == 0 {
				continue
			}
			if !image.Pt(x, y).In(editedBounds) {
				continue
			}
			out.SetRGBA(x, y, blend(out.RGBAAt(x, y), rgbaAt(edited, x, y), alpha))
		}
	}
	return out
}

func rgbaAt(img image.Image, x, y int) color.RGBA {
	switch src := img.(type) {
	case *image.RGBA:
		return src.RGBAAt(x, y)
	case *image.NRGBA:
		c := src.NRGBAAt(x, y)
		if c.A == 255 {
			return color.RGBA{R: c.R, G: c.G, B: c.B, A: 255}
		}
		aa := uint32(c.A)
		return color.RGBA{
			R: uint8(((uint32(c.R) * 257 * aa) / 0xff) >> 8),
			G: uint8(((uint32(c.G) * 257 * aa) / 0xff) >> 8),
			B: uint8(((uint32(c.B) * 257 * aa) / 0xff) >> 8),
			A: c.A,
		}
	case *image.Gray:
		v := src.GrayAt(x, y).Y
		return color.RGBA{R: v, G: v, B: v, A: 255}
	default:
		r, g, bl, a := img.At(x, y).RGBA()
		return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(bl >> 8), A: uint8(a >> 8)}
	}
}

// Height converts an image to luminance height, applying a deterministic box blur with the requested radius before returning an 8-bit grayscale image. The blur samples past the edges with mode: Wrap keeps a seamless tile seamless, Clamp suits sprites.
func Height(img image.Image, blur int, mode SampleMode) *image.Gray {
	b := bounds(img)
	out := image.NewGray(b)
	if img == nil || b.Empty() {
		return out
	}
	w, h := b.Dx(), b.Dy()
	switch src := img.(type) {
	case *image.Gray:
		if blur > 0 {
			boxBlurInto(src, out, blur, mode)
			return out
		}
		for y := 0; y < h; y++ {
			copy(out.Pix[y*out.Stride:y*out.Stride+w], src.Pix[y*src.Stride:y*src.Stride+w])
		}
		return out

	case *image.RGBA:
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+w]
			for x := 0; x < w; x++ {
				off := x * 4
				v := ((299*int(srcRow[off]) + 587*int(srcRow[off+1]) + 114*int(srcRow[off+2])) * 257) / 1000
				dstRow[x] = uint8(v >> 8)
			}
		}

	case *image.NRGBA:
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+w]
			for x := 0; x < w; x++ {
				off := x * 4
				a := srcRow[off+3]
				var r, g, bl int
				if a == 255 {
					r = int(srcRow[off]) * 257
					g = int(srcRow[off+1]) * 257
					bl = int(srcRow[off+2]) * 257
				} else {
					aa := uint32(a)
					r = int((uint32(srcRow[off]) * 257 * aa) / 0xff)
					g = int((uint32(srcRow[off+1]) * 257 * aa) / 0xff)
					bl = int((uint32(srcRow[off+2]) * 257 * aa) / 0xff)
				}
				v := (299*r + 587*g + 114*bl) / 1000
				dstRow[x] = uint8(v >> 8)
			}
		}

	default:
		for y := 0; y < h; y++ {
			dstRow := out.Pix[y*out.Stride : y*out.Stride+w]
			sy := b.Min.Y + y
			for x := 0; x < w; x++ {
				r, g, bl, _ := img.At(b.Min.X+x, sy).RGBA()
				v := (299*int(r) + 587*int(g) + 114*int(bl)) / 1000
				dstRow[x] = uint8(v >> 8)
			}
		}
	}
	if blur <= 0 {
		return out
	}
	boxBlurInto(out, out, blur, mode)
	return out
}

// SampleMode selects how Height and Normal sample pixels past the image edges.
type SampleMode uint8

const (
	// Wrap samples the opposite edge, for textures that repeat.
	Wrap SampleMode = iota
	// Clamp repeats the nearest edge pixel, for sprites and other images that do not repeat.
	Clamp
)

// GreenAxis selects which image direction a positive green channel points to in a normal map.
type GreenAxis uint8

const (
	// GreenDown points +G toward increasing image y (screen down), the convention lights2d.ShadeNormalMap decodes.
	GreenDown GreenAxis = iota
	// GreenUp points +G toward decreasing image y (up, -V), the glTF convention render3d's NormalTexture uses.
	GreenUp
)

func writeNormalPixel(dst []byte, left, right, up, down, strength float64, green GreenAxis) {
	nx := -(right - left) * strength
	ny := -(down - up) * strength
	if green == GreenUp {
		ny = -ny
	}
	nz := 1.0
	length := math.Sqrt(nx*nx + ny*ny + nz*nz)
	nx, ny, nz = nx/length, ny/length, nz/length
	dst[0] = toByte(nx)
	dst[1] = toByte(ny)
	dst[2] = toByte(nz)
	dst[3] = 255
}

// Normal derives an RGBA8 tangent-space normal map from a height image using central differences. A flat area encodes as (128, 128, 255); green selects the sign of the green channel so the map matches lights2d (GreenDown) or render3d (GreenUp).
func Normal(height image.Image, strength float64, mode SampleMode, green GreenAxis) *image.NRGBA {
	b := bounds(height)
	out := image.NewNRGBA(b)
	if height == nil || b.Empty() {
		return out
	}
	w, h := b.Dx(), b.Dy()

	switch src := height.(type) {
	case *image.Gray:
		leftEdge := resolveSample(-1, w, mode)
		rightEdge := resolveSample(w, w, mode)
		rightOfZero := resolveSample(1, w, mode)
		for y := 0; y < h; y++ {
			rowCur := src.Pix[y*src.Stride : y*src.Stride+w]
			yUp := resolveSample(y-1, h, mode)
			yDown := resolveSample(y+1, h, mode)
			rowUp := src.Pix[yUp*src.Stride : yUp*src.Stride+w]
			rowDown := src.Pix[yDown*src.Stride : yDown*src.Stride+w]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+w*4]
			_ = rowCur[w-1]
			_ = rowUp[w-1]
			_ = rowDown[w-1]
			_ = dstRow[w*4-1]
			writeNormalPixel(dstRow[0:4], grayYToFloat[rowCur[leftEdge]], grayYToFloat[rowCur[rightOfZero]], grayYToFloat[rowUp[0]], grayYToFloat[rowDown[0]], strength, green)
			for x := 1; x < w-1; x++ {
				off := x * 4
				writeNormalPixel(dstRow[off:off+4], grayYToFloat[rowCur[x-1]], grayYToFloat[rowCur[x+1]], grayYToFloat[rowUp[x]], grayYToFloat[rowDown[x]], strength, green)
			}
			if w > 1 {
				last := w - 1
				off := last * 4
				writeNormalPixel(dstRow[off:off+4], grayYToFloat[rowCur[last-1]], grayYToFloat[rowCur[rightEdge]], grayYToFloat[rowUp[last]], grayYToFloat[rowDown[last]], strength, green)
			}
		}
		return out

	case *image.RGBA:
		leftEdge := resolveSample(-1, w, mode) * 4
		rightEdge := resolveSample(w, w, mode) * 4
		rightOfZero := resolveSample(1, w, mode) * 4
		rowBytes := w * 4
		for y := 0; y < h; y++ {
			rowCur := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			yUp := resolveSample(y-1, h, mode)
			yDown := resolveSample(y+1, h, mode)
			rowUp := src.Pix[yUp*src.Stride : yUp*src.Stride+rowBytes]
			rowDown := src.Pix[yDown*src.Stride : yDown*src.Stride+rowBytes]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+rowBytes]
			writeNormalPixel(
				dstRow[0:4],
				rgbaToGrayFloat(rowCur[leftEdge], rowCur[leftEdge+1], rowCur[leftEdge+2]),
				rgbaToGrayFloat(rowCur[rightOfZero], rowCur[rightOfZero+1], rowCur[rightOfZero+2]),
				rgbaToGrayFloat(rowUp[0], rowUp[1], rowUp[2]),
				rgbaToGrayFloat(rowDown[0], rowDown[1], rowDown[2]),
				strength, green,
			)
			for x := 1; x < w-1; x++ {
				off := x * 4
				writeNormalPixel(
					dstRow[off:off+4],
					rgbaToGrayFloat(rowCur[off-4], rowCur[off-3], rowCur[off-2]),
					rgbaToGrayFloat(rowCur[off+4], rowCur[off+5], rowCur[off+6]),
					rgbaToGrayFloat(rowUp[off], rowUp[off+1], rowUp[off+2]),
					rgbaToGrayFloat(rowDown[off], rowDown[off+1], rowDown[off+2]),
					strength, green,
				)
			}
			if w > 1 {
				off := (w - 1) * 4
				writeNormalPixel(
					dstRow[off:off+4],
					rgbaToGrayFloat(rowCur[off-4], rowCur[off-3], rowCur[off-2]),
					rgbaToGrayFloat(rowCur[rightEdge], rowCur[rightEdge+1], rowCur[rightEdge+2]),
					rgbaToGrayFloat(rowUp[off], rowUp[off+1], rowUp[off+2]),
					rgbaToGrayFloat(rowDown[off], rowDown[off+1], rowDown[off+2]),
					strength, green,
				)
			}
		}
		return out

	case *image.NRGBA:
		leftEdge := resolveSample(-1, w, mode) * 4
		rightEdge := resolveSample(w, w, mode) * 4
		rightOfZero := resolveSample(1, w, mode) * 4
		rowBytes := w * 4
		for y := 0; y < h; y++ {
			rowCur := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			yUp := resolveSample(y-1, h, mode)
			yDown := resolveSample(y+1, h, mode)
			rowUp := src.Pix[yUp*src.Stride : yUp*src.Stride+rowBytes]
			rowDown := src.Pix[yDown*src.Stride : yDown*src.Stride+rowBytes]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+rowBytes]
			writeNormalPixel(
				dstRow[0:4],
				nrgbaToGrayFloat(rowCur[leftEdge], rowCur[leftEdge+1], rowCur[leftEdge+2], rowCur[leftEdge+3]),
				nrgbaToGrayFloat(rowCur[rightOfZero], rowCur[rightOfZero+1], rowCur[rightOfZero+2], rowCur[rightOfZero+3]),
				nrgbaToGrayFloat(rowUp[0], rowUp[1], rowUp[2], rowUp[3]),
				nrgbaToGrayFloat(rowDown[0], rowDown[1], rowDown[2], rowDown[3]),
				strength, green,
			)
			for x := 1; x < w-1; x++ {
				off := x * 4
				writeNormalPixel(
					dstRow[off:off+4],
					nrgbaToGrayFloat(rowCur[off-4], rowCur[off-3], rowCur[off-2], rowCur[off-1]),
					nrgbaToGrayFloat(rowCur[off+4], rowCur[off+5], rowCur[off+6], rowCur[off+7]),
					nrgbaToGrayFloat(rowUp[off], rowUp[off+1], rowUp[off+2], rowUp[off+3]),
					nrgbaToGrayFloat(rowDown[off], rowDown[off+1], rowDown[off+2], rowDown[off+3]),
					strength, green,
				)
			}
			if w > 1 {
				off := (w - 1) * 4
				writeNormalPixel(
					dstRow[off:off+4],
					nrgbaToGrayFloat(rowCur[off-4], rowCur[off-3], rowCur[off-2], rowCur[off-1]),
					nrgbaToGrayFloat(rowCur[rightEdge], rowCur[rightEdge+1], rowCur[rightEdge+2], rowCur[rightEdge+3]),
					nrgbaToGrayFloat(rowUp[off], rowUp[off+1], rowUp[off+2], rowUp[off+3]),
					nrgbaToGrayFloat(rowDown[off], rowDown[off+1], rowDown[off+2], rowDown[off+3]),
					strength, green,
				)
			}
		}
		return out
	}

	for y := b.Min.Y; y < b.Max.Y; y++ {
		dstRow := out.Pix[(y-b.Min.Y)*out.Stride:]
		for x := b.Min.X; x < b.Max.X; x++ {
			left := heightSample(height, x-1, y, mode)
			right := heightSample(height, x+1, y, mode)
			up := heightSample(height, x, y-1, mode)
			down := heightSample(height, x, y+1, mode)
			off := (x - b.Min.X) * 4
			writeNormalPixel(dstRow[off:off+4], left, right, up, down, strength, green)
		}
	}
	return out
}

func rgbaToGrayFloat(r, g, b uint8) float64 {
	return (0.299*float64(uint32(r)*257) + 0.587*float64(uint32(g)*257) + 0.114*float64(uint32(b)*257)) / 65535
}

func nrgbaToGrayFloat(r, g, b, a uint8) float64 {
	if a == 255 {
		return rgbaToGrayFloat(r, g, b)
	}
	aa := uint32(a)
	rr := (uint32(r) * 257 * aa) / 0xff
	gg := (uint32(g) * 257 * aa) / 0xff
	bb := (uint32(b) * 257 * aa) / 0xff
	return (0.299*float64(rr) + 0.587*float64(gg) + 0.114*float64(bb)) / 65535
}

// Roughness derives an inverted, contrast-stretched grayscale roughness map.
func Roughness(height image.Image, contrast float64) *image.Gray {
	b := bounds(height)
	out := image.NewGray(b)
	if height == nil || b.Empty() {
		return out
	}
	if contrast <= 0 || math.IsNaN(contrast) {
		contrast = 1
	}
	w, h := b.Dx(), b.Dy()
	switch src := height.(type) {
	case *image.Gray:
		minY, maxY := uint8(255), uint8(0)
		for y := 0; y < h; y++ {
			row := src.Pix[y*src.Stride : y*src.Stride+w]
			for _, v := range row {
				if v < minY {
					minY = v
				}
				if v > maxY {
					maxY = v
				}
			}
		}
		minV, maxV := grayYToFloat[minY], grayYToFloat[maxY]
		span := maxV - minV
		if span == 0 {
			span = 1
		}
		var lut [256]uint8
		for i := int(minY); i <= int(maxY); i++ {
			v := (grayYToFloat[i] - minV) / span
			v = (v-0.5)*contrast + 0.5
			v = 1 - clamp(v)
			lut[i] = uint8(math.Round(v * 255))
		}
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+w]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+w]
			for x := 0; x < w; x++ {
				dstRow[x] = lut[srcRow[x]]
			}
		}
		return out

	case *image.RGBA:
		minV, maxV := 1.0, 0.0
		rowBytes := w * 4
		for y := 0; y < h; y++ {
			row := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			for off := 0; off < rowBytes; off += 4 {
				v := rgbaToGrayFloat(row[off], row[off+1], row[off+2])
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
		}
		span := maxV - minV
		if span == 0 {
			span = 1
		}
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+w]
			for x := 0; x < w; x++ {
				off := x * 4
				v := (rgbaToGrayFloat(srcRow[off], srcRow[off+1], srcRow[off+2]) - minV) / span
				v = (v-0.5)*contrast + 0.5
				v = 1 - clamp(v)
				dstRow[x] = uint8(math.Round(v * 255))
			}
		}
		return out

	case *image.NRGBA:
		minV, maxV := 1.0, 0.0
		rowBytes := w * 4
		for y := 0; y < h; y++ {
			row := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			for off := 0; off < rowBytes; off += 4 {
				v := nrgbaToGrayFloat(row[off], row[off+1], row[off+2], row[off+3])
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
		}
		span := maxV - minV
		if span == 0 {
			span = 1
		}
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+w]
			for x := 0; x < w; x++ {
				off := x * 4
				v := (nrgbaToGrayFloat(srcRow[off], srcRow[off+1], srcRow[off+2], srcRow[off+3]) - minV) / span
				v = (v-0.5)*contrast + 0.5
				v = 1 - clamp(v)
				dstRow[x] = uint8(math.Round(v * 255))
			}
		}
		return out
	}

	minV, maxV := 1.0, 0.0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			v := grayValue(height.At(x, y))
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
	}
	span := maxV - minV
	if span == 0 {
		span = 1
	}
	for y := 0; y < h; y++ {
		dstRow := out.Pix[y*out.Stride : y*out.Stride+w]
		sy := b.Min.Y + y
		for x := 0; x < w; x++ {
			v := (grayValue(height.At(b.Min.X+x, sy)) - minV) / span
			v = (v-0.5)*contrast + 0.5
			v = 1 - clamp(v)
			dstRow[x] = uint8(math.Round(v * 255))
		}
	}
	return out
}

// PowerOfTwoSize returns the smallest power of two at or above n, and 1 for any n at or below 1. A texture axis already a power of two keeps its size.
func PowerOfTwoSize(n int) int {
	if n <= 1 {
		return 1
	}
	return 1 << bits.Len(uint(n-1))
}

// Scale resamples img to a width×height RGBA image with a separable triangle
// filter. Enlarging interpolates linearly; shrinking averages every source pixel
// inside an output pixel's footprint, so reducing a tile does not alias away a
// row or column. mode selects how samples past the edges are taken: Wrap keeps
// a seamless tile seamless at the new size, Clamp suits sprites. A width or
// height already equal to the source size is left alone. Output is
// byte-identical across runs.
func Scale(img image.Image, width, height int, mode SampleMode) *image.RGBA {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	b := bounds(img)
	if img == nil || b.Empty() || width == 0 || height == 0 {
		return out
	}
	srcW, srcH := b.Dx(), b.Dy()
	if width == srcW && height == srcH {
		copyToRGBA(out, img, b)
		return out
	}

	xTaps, xSpans, _ := scaleTapsFlat(srcW, width, mode, true)
	yTaps, ySpans, maxYTaps := scaleTapsFlat(srcH, height, mode, false)

	rowStride := width * 4
	capRows := max(1, maxYTaps)
	ring := make([]float64, capRows*rowStride)
	slotSY := make([]int, capRows)
	for i := range slotSY {
		slotSY[i] = -1
	}
	acc := make([]float64, rowStride)
	lastSY, lastSlot := -1, -1

	resampleRow := func(sy int, dst []float64) {
		switch src := img.(type) {
		case *image.RGBA:
			srcRow := src.Pix[sy*src.Stride : sy*src.Stride+srcW*4]
			for x := 0; x < width; x++ {
				sp := xSpans[x]
				var rAcc, gAcc, bAcc, aAcc float64
				for _, t := range xTaps[sp.start:sp.end] {
					off := t.index * 4
					w := t.weight
					rAcc += float64(srcRow[off]) * w
					gAcc += float64(srcRow[off+1]) * w
					bAcc += float64(srcRow[off+2]) * w
					aAcc += float64(srcRow[off+3]) * w
				}
				o := x * 4
				dst[o] = rAcc
				dst[o+1] = gAcc
				dst[o+2] = bAcc
				dst[o+3] = aAcc
			}
		case *image.NRGBA:
			srcRow := src.Pix[sy*src.Stride : sy*src.Stride+srcW*4]
			for x := 0; x < width; x++ {
				sp := xSpans[x]
				var rAcc, gAcc, bAcc, aAcc float64
				for _, t := range xTaps[sp.start:sp.end] {
					off := t.index * 4
					w := t.weight
					a := srcRow[off+3]
					if a == 255 {
						rAcc += float64(srcRow[off]) * w
						gAcc += float64(srcRow[off+1]) * w
						bAcc += float64(srcRow[off+2]) * w
						aAcc += 255.0 * w
					} else {
						aa := uint32(a)
						r := (uint32(srcRow[off]) * 257 * aa) / 0xff
						g := (uint32(srcRow[off+1]) * 257 * aa) / 0xff
						bl := (uint32(srcRow[off+2]) * 257 * aa) / 0xff
						rAcc += float64(r) / 257 * w
						gAcc += float64(g) / 257 * w
						bAcc += float64(bl) / 257 * w
						aAcc += float64(a) * w
					}
				}
				o := x * 4
				dst[o] = rAcc
				dst[o+1] = gAcc
				dst[o+2] = bAcc
				dst[o+3] = aAcc
			}
		case *image.Gray:
			srcRow := src.Pix[sy*src.Stride : sy*src.Stride+srcW]
			for x := 0; x < width; x++ {
				sp := xSpans[x]
				var yAcc, aAcc float64
				for _, t := range xTaps[sp.start:sp.end] {
					w := t.weight
					yAcc += float64(srcRow[t.index]) * w
					aAcc += 255.0 * w
				}
				o := x * 4
				dst[o] = yAcc
				dst[o+1] = yAcc
				dst[o+2] = yAcc
				dst[o+3] = aAcc
			}
		default:
			py := b.Min.Y + sy
			for x := 0; x < width; x++ {
				sp := xSpans[x]
				var rAcc, gAcc, bAcc, aAcc float64
				for _, t := range xTaps[sp.start:sp.end] {
					r, g, bl, a := img.At(b.Min.X+t.index, py).RGBA()
					w := t.weight
					rAcc += float64(r) / 257 * w
					gAcc += float64(g) / 257 * w
					bAcc += float64(bl) / 257 * w
					aAcc += float64(a) / 257 * w
				}
				o := x * 4
				dst[o] = rAcc
				dst[o+1] = gAcc
				dst[o+2] = bAcc
				dst[o+3] = aAcc
			}
		}
	}

	getRow := func(i int) []float64 {
		sy := resolveSample(i, srcH, mode)
		if sy == lastSY {
			return ring[lastSlot*rowStride : (lastSlot+1)*rowStride]
		}
		slot := ((i % capRows) + capRows) % capRows
		rowSlice := ring[slot*rowStride : (slot+1)*rowStride]
		if slotSY[slot] != sy {
			resampleRow(sy, rowSlice)
			slotSY[slot] = sy
		}
		lastSY, lastSlot = sy, slot
		return rowSlice
	}

	for y := 0; y < height; y++ {
		ysp := ySpans[y]
		taps := yTaps[ysp.start:ysp.end]
		firstRow := getRow(taps[0].index)
		w0 := taps[0].weight
		for k := 0; k < rowStride; k++ {
			acc[k] = firstRow[k] * w0
		}
		for ti := 1; ti < len(taps); ti++ {
			r := getRow(taps[ti].index)
			wt := taps[ti].weight
			for k := 0; k < rowStride; k++ {
				acc[k] += r[k] * wt
			}
		}
		dstRow := out.Pix[y*out.Stride : y*out.Stride+rowStride]
		for k := 0; k < rowStride; k++ {
			dstRow[k] = toByteRange(acc[k])
		}
	}
	return out
}

// scaleTap is one source sample of an output pixel, with its share of the filter.
type scaleTap struct {
	// index is the source coordinate the tap weights, which may fall past either edge for Wrap and Clamp to resolve.
	index  int
	weight float64
}

type tapSpan struct {
	start int
	end   int
}

// scaleTapsFlat returns the triangle-filter taps for every output coordinate of
// one axis packed into a single slice alongside per-coordinate ranges and the
// maximum tap count for any single output coordinate.
func scaleTapsFlat(src, dst int, mode SampleMode, resolveIndex bool) ([]scaleTap, []tapSpan, int) {
	step := float64(src) / float64(dst)
	radius := math.Max(1, step)
	estPerDst := int(math.Ceil(2*radius)) + 2
	taps := make([]scaleTap, 0, dst*estPerDst)
	spans := make([]tapSpan, dst)
	maxLen := 0
	for o := 0; o < dst; o++ {
		center := (float64(o)+0.5)*step - 0.5
		first := int(math.Floor(center - radius))
		last := int(math.Ceil(center + radius))
		var sum float64
		for i := first; i <= last; i++ {
			if w := 1 - math.Abs(float64(i)-center)/radius; w > 0 {
				sum += w
			}
		}
		start := len(taps)
		for i := first; i <= last; i++ {
			w := 1 - math.Abs(float64(i)-center)/radius
			if w <= 0 {
				continue
			}
			idx := i
			if resolveIndex {
				idx = resolveSample(i, src, mode)
			}
			taps = append(taps, scaleTap{index: idx, weight: w / sum})
		}
		end := len(taps)
		spans[o] = tapSpan{start: start, end: end}
		if end-start > maxLen {
			maxLen = end - start
		}
	}
	return taps, spans, maxLen
}

// resolveSample maps a source coordinate that may be negative or past size to a real pixel under mode.
func resolveSample(i, size int, mode SampleMode) int {
	if mode == Wrap {
		return ((i % size) + size) % size
	}
	return min(max(i, 0), size-1)
}

// toByteRange rounds a 0-255 channel value to 8 bits.
func toByteRange(v float64) uint8 {
	return uint8(math.Round(clamp(v/255) * 255))
}

func bounds(img image.Image) image.Rectangle {
	if img == nil {
		return image.Rectangle{}
	}
	return img.Bounds()
}

func cloneRGBA(img image.Image, b image.Rectangle) *image.RGBA {
	out := image.NewRGBA(b)
	if img != nil && !b.Empty() {
		copyToRGBA(out, img, b)
	}
	return out
}

func copyToRGBA(out *image.RGBA, img image.Image, b image.Rectangle) {
	w, h := b.Dx(), b.Dy()
	rowBytes := w * 4
	switch src := img.(type) {
	case *image.RGBA:
		for y := 0; y < h; y++ {
			copy(out.Pix[y*out.Stride:y*out.Stride+rowBytes], src.Pix[y*src.Stride:y*src.Stride+rowBytes])
		}
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+rowBytes]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+rowBytes]
			for off := 0; off < rowBytes; off += 4 {
				a := srcRow[off+3]
				if a == 255 {
					dstRow[off] = srcRow[off]
					dstRow[off+1] = srcRow[off+1]
					dstRow[off+2] = srcRow[off+2]
					dstRow[off+3] = 255
				} else {
					aa := uint32(a)
					dstRow[off] = uint8(((uint32(srcRow[off]) * 257 * aa) / 0xff) >> 8)
					dstRow[off+1] = uint8(((uint32(srcRow[off+1]) * 257 * aa) / 0xff) >> 8)
					dstRow[off+2] = uint8(((uint32(srcRow[off+2]) * 257 * aa) / 0xff) >> 8)
					dstRow[off+3] = a
				}
			}
		}
	case *image.Gray:
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+w]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+rowBytes]
			for x := 0; x < w; x++ {
				v := srcRow[x]
				off := x * 4
				dstRow[off] = v
				dstRow[off+1] = v
				dstRow[off+2] = v
				dstRow[off+3] = 255
			}
		}
	default:
		for y := 0; y < h; y++ {
			dstRow := out.Pix[y*out.Stride : y*out.Stride+rowBytes]
			sy := b.Min.Y + y
			for x := 0; x < w; x++ {
				r, g, bl, a := img.At(b.Min.X+x, sy).RGBA()
				off := x * 4
				dstRow[off] = uint8(r >> 8)
				dstRow[off+1] = uint8(g >> 8)
				dstRow[off+2] = uint8(bl >> 8)
				dstRow[off+3] = uint8(a >> 8)
			}
		}
	}
}

func average(a, b color.RGBA) color.RGBA {
	return color.RGBA{uint8((uint16(a.R) + uint16(b.R)) / 2), uint8((uint16(a.G) + uint16(b.G)) / 2), uint8((uint16(a.B) + uint16(b.B)) / 2), uint8((uint16(a.A) + uint16(b.A)) / 2)}
}
func blend(a, b color.RGBA, t float64) color.RGBA {
	t = clamp(t)
	return color.RGBA{uint8(math.Round(float64(a.R)*(1-t) + float64(b.R)*t)), uint8(math.Round(float64(a.G)*(1-t) + float64(b.G)*t)), uint8(math.Round(float64(a.B)*(1-t) + float64(b.B)*t)), uint8(math.Round(float64(a.A)*(1-t) + float64(b.A)*t))}
}
func cosineFade(i, n int) float64 {
	if n <= 1 {
		return 1
	}
	return 0.5 + 0.5*math.Cos(math.Pi*float64(i)/float64(n-1))
}
func featherAlpha(distance, band int) float64 {
	if distance > band {
		return 0
	}
	return 0.5 + 0.5*math.Cos(math.Pi*float64(distance)/float64(band))
}
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
func clamp(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
func grayValue(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	return (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 65535
}
func toByte(v float64) uint8 { return uint8(math.Round(clamp(v*0.5+0.5) * 255)) }
func heightSample(img image.Image, x, y int, mode SampleMode) float64 {
	x, y = samplePoint(img.Bounds(), x, y, mode)
	return grayValue(img.At(x, y))
}
func samplePoint(b image.Rectangle, x, y int, mode SampleMode) (int, int) {
	if mode == Wrap {
		x = b.Min.X + ((x-b.Min.X)%b.Dx()+b.Dx())%b.Dx()
		y = b.Min.Y + ((y-b.Min.Y)%b.Dy()+b.Dy())%b.Dy()
		return x, y
	}
	return min(max(x, b.Min.X), b.Max.X-1), min(max(y, b.Min.Y), b.Max.Y-1)
}

// boxBlurInto performs an exact 2-pass separable sliding-window box blur of
// src into dst (src and dst may alias). Pass 1 stores exact undivided
// horizontal window sums; pass 2 accumulates vertical window sums and divides
// once by (2*radius+1)^2, matching a 2D brute-force box blur bit for bit.
func boxBlurInto(src, dst *image.Gray, radius int, mode SampleMode) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	total := w * h
	sc := boxBlurScratchPool.Get().(*boxBlurScratch)
	if cap(sc.tmp) < total {
		sc.tmp = make([]int, total)
	} else {
		sc.tmp = sc.tmp[:total]
	}
	if cap(sc.colSum) < w {
		sc.colSum = make([]int, w)
	} else {
		sc.colSum = sc.colSum[:w]
	}
	defer func() {
		if cap(sc.tmp) <= 1<<20 {
			boxBlurScratchPool.Put(sc)
		}
	}()

	tmp := sc.tmp
	diam := 2*radius + 1

	// Pass 1: horizontal sliding window sum per row.
	if diam <= w {
		rightLimit := w - 1 - radius
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+w]
			tmpRow := tmp[y*w : y*w+w]
			sum := 0
			for k := -radius; k <= radius; k++ {
				sum += int(srcRow[resolveSample(k, w, mode)])
			}
			tmpRow[0] = sum
			for x := 1; x <= radius; x++ {
				sum += int(srcRow[x+radius]) - int(srcRow[resolveSample(x-1-radius, w, mode)])
				tmpRow[x] = sum
			}
			for x := radius + 1; x <= rightLimit; x++ {
				sum += int(srcRow[x+radius]) - int(srcRow[x-1-radius])
				tmpRow[x] = sum
			}
			for x := rightLimit + 1; x < w; x++ {
				sum += int(srcRow[resolveSample(x+radius, w, mode)]) - int(srcRow[x-1-radius])
				tmpRow[x] = sum
			}
		}
	} else {
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride : y*src.Stride+w]
			tmpRow := tmp[y*w : y*w+w]
			sum := 0
			for k := -radius; k <= radius; k++ {
				sum += int(srcRow[resolveSample(k, w, mode)])
			}
			tmpRow[0] = sum
			for x := 1; x < w; x++ {
				sum += int(srcRow[resolveSample(x+radius, w, mode)]) - int(srcRow[resolveSample(x-1-radius, w, mode)])
				tmpRow[x] = sum
			}
		}
	}

	// Pass 2: vertical sliding window sum in row-major order, dividing once by diam*diam.
	colSum := sc.colSum
	clear(colSum)
	for k := -radius; k <= radius; k++ {
		row := tmp[resolveSample(k, h, mode)*w : (resolveSample(k, h, mode)+1)*w]
		for x := 0; x < w; x++ {
			colSum[x] += row[x]
		}
	}
	n := uint(diam * diam)
	dstRow := dst.Pix[0:w]
	for x := 0; x < w; x++ {
		dstRow[x] = uint8(uint(colSum[x]) / n)
	}
	for y := 1; y < h; y++ {
		addY := resolveSample(y+radius, h, mode)
		subY := resolveSample(y-1-radius, h, mode)
		addRow := tmp[addY*w : (addY+1)*w]
		subRow := tmp[subY*w : (subY+1)*w]
		dstRow = dst.Pix[y*dst.Stride : y*dst.Stride+w]
		for x := 0; x < w; x++ {
			s := colSum[x] + addRow[x] - subRow[x]
			colSum[x] = s
			dstRow[x] = uint8(uint(s) / n)
		}
	}
}
