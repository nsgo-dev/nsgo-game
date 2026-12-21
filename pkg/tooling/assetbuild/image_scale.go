package assetbuild

import (
	"image"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
)

var (
	scaleSRGBOnce sync.Once
	scaleSRGBLUT  [256]float64
)

func ensureScaleSRGBLUT() {
	scaleSRGBOnce.Do(func() {
		for i := range 256 {
			s := float64(i) / 255.0
			if s <= 0.04045 {
				scaleSRGBLUT[i] = s / 12.92
			} else {
				scaleSRGBLUT[i] = math.Pow((s+0.055)/1.055, 2.4)
			}
		}
	})
}

func scaleLinearToSRGBByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	var s float64
	if v <= 0.0031308 {
		s = v * 12.92
	} else {
		s = 1.055*math.Pow(v, 1.0/2.4) - 0.055
	}
	return clampScaleByte(int(math.Round(s * 255.0)))
}

func clampScaleByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// downscaleMaxSize downscales img so its longest side is at most maxSize while
// preserving aspect ratio (with each side at least 1 pixel). When maxSize <= 0
// or img already fits within maxSize, img is returned unchanged. Downsampling
// uses an exact area-weighted box filter: when srgb is true (color textures),
// RGB channels are alpha-premultiplied in linear light to prevent transparent
// fringe bleeding; when srgb is false (linear data textures such as normal or
// ORM maps whose alpha channel may hold independent data), all four channels
// are averaged independently by geometric area.
func downscaleMaxSize(img image.Image, maxSize int, srgb bool) image.Image {
	if maxSize <= 0 || img == nil {
		return img
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 || (srcW <= maxSize && srcH <= maxSize) {
		return img
	}
	var dstW, dstH int
	if srcW >= srcH {
		dstW = maxSize
		dstH = max(1, int(math.Round(float64(srcH)*float64(maxSize)/float64(srcW))))
	} else {
		dstH = maxSize
		dstW = max(1, int(math.Round(float64(srcW)*float64(maxSize)/float64(srcH))))
	}
	return downsampleAreaBox(ktx2.ToNRGBA(img), dstW, dstH, srgb)
}

func downsampleAreaBox(src *image.NRGBA, dstW, dstH int, srgb bool) *image.NRGBA {
	if srgb {
		ensureScaleSRGBLUT()
	}
	srcW := src.Bounds().Dx()
	srcH := src.Bounds().Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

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

			var sumR, sumG, sumB, sumA, sumW, sumWA float64
			for sy := iy0; sy <= iy1; sy++ {
				wy := min(float64(sy+1), sy1) - max(float64(sy), sy0)
				if wy <= 0 {
					continue
				}
				rowOff := sy * src.Stride
				for sx := ix0; sx <= ix1; sx++ {
					wx := min(float64(sx+1), sx1) - max(float64(sx), sx0)
					if wx <= 0 {
						continue
					}
					w := wx * wy
					off := rowOff + sx*4
					r := src.Pix[off+0]
					g := src.Pix[off+1]
					bl := src.Pix[off+2]
					a := src.Pix[off+3]

					if srgb {
						aw := w * (float64(a) / 255.0)
						sumR += scaleSRGBLUT[r] * aw
						sumG += scaleSRGBLUT[g] * aw
						sumB += scaleSRGBLUT[bl] * aw
						sumWA += aw
					} else {
						sumR += float64(r) * w
						sumG += float64(g) * w
						sumB += float64(bl) * w
					}
					sumA += float64(a) * w
					sumW += w
				}
			}

			outOff := dy*dst.Stride + dx*4
			if sumW <= 0 {
				continue
			}
			invW := 1.0 / sumW
			if srgb {
				if sumWA > 0 {
					invWA := 1.0 / sumWA
					dst.Pix[outOff+0] = scaleLinearToSRGBByte(sumR * invWA)
					dst.Pix[outOff+1] = scaleLinearToSRGBByte(sumG * invWA)
					dst.Pix[outOff+2] = scaleLinearToSRGBByte(sumB * invWA)
				}
			} else {
				dst.Pix[outOff+0] = clampScaleByte(int(math.Round(sumR * invW)))
				dst.Pix[outOff+1] = clampScaleByte(int(math.Round(sumG * invW)))
				dst.Pix[outOff+2] = clampScaleByte(int(math.Round(sumB * invW)))
			}
			dst.Pix[outOff+3] = clampScaleByte(int(math.Round(sumA * invW)))
		}
	}
	return dst
}
