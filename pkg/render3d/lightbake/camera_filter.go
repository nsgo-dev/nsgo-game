package lightbake

import (
	"fmt"
	"math"
)

const (
	// MinCameraFilterWidth is the smallest non-zero CameraRenderOptions.FilterWidth RenderCamera accepts, in pixels.
	MinCameraFilterWidth = 0.01
	// MaxCameraFilterWidth is the largest CameraRenderOptions.FilterWidth RenderCamera accepts, in pixels.
	MaxCameraFilterWidth = 10

	// pixelFilterCells is the resolution of the tabulated CDF over one half of a filter. The sampled density is constant inside a cell, so its variance differs from the filter's by about a twelfth of a squared cell.
	pixelFilterCells = 512
)

// PixelFilter selects the reconstruction filter [RenderCamera] averages each pixel with. See [CameraRenderOptions.FilterWidth] for its width.
type PixelFilter uint8

const (
	// PixelFilterBox weighs a square of FilterWidth pixels evenly. The default one-pixel width covers exactly the pixel.
	PixelFilterBox PixelFilter = iota
	// PixelFilterGaussian is a Gaussian with a standard deviation of a quarter of FilterWidth.
	PixelFilterGaussian
	// PixelFilterBlackmanHarris is the four-term Blackman-Harris window, twice FilterWidth across, Cycles' default filter.
	PixelFilterBlackmanHarris
)

// String returns the filter's name.
func (f PixelFilter) String() string {
	switch f {
	case PixelFilterBox:
		return "box"
	case PixelFilterGaussian:
		return "gaussian"
	case PixelFilterBlackmanHarris:
		return "blackman-harris"
	}
	return fmt.Sprintf("PixelFilter(%d)", uint8(f))
}

func (o *CameraRenderOptions) validateFilter() error {
	if o.Filter > PixelFilterBlackmanHarris {
		return fmt.Errorf("lightbake: unknown pixel filter %d", o.Filter)
	}
	if w := o.FilterWidth; w != 0 && !(w >= MinCameraFilterWidth && w <= MaxCameraFilterWidth) {
		return fmt.Errorf("lightbake: pixel filter width %v must be within %v..%v (0 uses the filter's default)", w, MinCameraFilterWidth, MaxCameraFilterWidth)
	}
	return nil
}

// pixelFilterSampler draws offsets from the pixel center, in pixels, distributed as a separable reconstruction filter. Drawing them in proportion to the filter keeps every camera sample at unit weight, which the adaptive variance estimate and sample plans rely on.
type pixelFilterSampler struct {
	// radius is half the filter's support.
	radius float32
	// cdf is the normalized integral of the filter from the center out to i/pixelFilterCells of radius, nil for a box.
	cdf []float32
}

// newPixelFilterSampler returns nil for the default one-pixel box, whose jitter renderPixel draws directly.
func newPixelFilterSampler(filter PixelFilter, width float64) *pixelFilterSampler {
	if width == 0 {
		width = 1.5
		if filter == PixelFilterBox {
			width = 1
		}
	}
	// Both curves are functions of the distance from the center as a fraction of the support's half width, with Cycles' supports of three and two times the nominal width.
	var radius float64
	var weight func(t float64) float64
	switch filter {
	case PixelFilterGaussian:
		radius = 1.5 * width
		weight = func(t float64) float64 { return math.Exp(-18 * t * t) }
	case PixelFilterBlackmanHarris:
		radius = width
		weight = func(t float64) float64 {
			a := math.Pi * t
			return 0.35875 + 0.48829*math.Cos(a) + 0.14128*math.Cos(2*a) + 0.01168*math.Cos(3*a)
		}
	default:
		if width == 1 {
			return nil
		}
		return &pixelFilterSampler{radius: float32(width / 2)}
	}
	var sums [pixelFilterCells + 1]float64
	for i := range pixelFilterCells {
		sums[i+1] = sums[i] + weight((float64(i)+0.5)/pixelFilterCells)
	}
	cdf := make([]float32, len(sums))
	for i, s := range sums {
		cdf[i] = float32(s / sums[pixelFilterCells])
	}
	return &pixelFilterSampler{radius: float32(radius), cdf: cdf}
}

// offset maps a uniform u in [0, 1) to an offset along one axis by inverting the filter's CDF, monotonically so stratified numbers stay stratified.
func (f *pixelFilterSampler) offset(u float32) float32 {
	t := 2*u - 1
	if f.cdf == nil {
		return t * f.radius
	}
	m := min(max(t, -t), 1)
	// Find the cell with cdf[lo] <= m <= cdf[lo+1].
	lo, hi := 0, len(f.cdf)-1
	for hi-lo > 1 {
		if mid := (lo + hi) / 2; f.cdf[mid] <= m {
			lo = mid
		} else {
			hi = mid
		}
	}
	x := float32(lo)
	if span := f.cdf[lo+1] - f.cdf[lo]; span > 0 {
		x += (m - f.cdf[lo]) / span
	}
	x *= f.radius / pixelFilterCells
	if t < 0 {
		return -x
	}
	return x
}
