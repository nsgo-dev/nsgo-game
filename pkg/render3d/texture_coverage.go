package render3d

import (
	"math"
	"sort"
)

// MaskCoverageCutoff returns the [TextureUpload.AlphaCoverageCutoff] for the base color texture of a material with alpha mode mode, alpha cutoff cutoff and base color factor alpha baseAlpha. For [AlphaMask] it is the texture alpha at which the material's alpha test (texture alpha times baseAlpha against cutoff) starts to pass; it is zero, which keeps the plain box-filtered mipmaps, for every other mode and for a test that every texture alpha passes (cutoff at or below zero) or none does (cutoff above baseAlpha, a non-positive baseAlpha, or a NaN).
func MaskCoverageCutoff(mode AlphaMode, cutoff, baseAlpha float32) float32 {
	if mode != AlphaMask || !(cutoff > 0) || !(baseAlpha > 0) {
		return 0
	}
	c := cutoff / baseAlpha
	if !(c <= 1) {
		return 0
	}
	return c
}

const (
	// coverageSubsamples is the number of bilinear samples per texel axis coverage is measured with, 4x4 per texel as in Castaño's method.
	coverageSubsamples = 4
	// coverageScaleSteps is the number of alpha scale buckets per unit of scale: the fitted scale is a multiple of 1/256, as fine as 8-bit alpha resolves.
	coverageScaleSteps = 256
	// maxCoverageScale is the largest alpha scale tried; it lifts every nonzero 8-bit alpha to 255.
	maxCoverageScale = 256
	// coverageBuckets is the number of scale buckets, the last one holding the samples no scale up to maxCoverageScale lets pass.
	coverageBuckets = maxCoverageScale*coverageScaleSteps + 2
)

// coverageWeights holds, for each subsample row and column, the bilinear weights of a cell's top-left, top-right, bottom-left and bottom-right corners. The subsamples sit at 1/8, 3/8, 5/8 and 7/8 of the cell between texel centers, so every texel's footprint holds 4x4 of them, and the weights are exact in binary.
var coverageWeights = func() (w [coverageSubsamples][coverageSubsamples][4]float64) {
	offsets := [coverageSubsamples]float64{0.125, 0.375, 0.625, 0.875}
	for sy, fy := range offsets {
		for sx, fx := range offsets {
			w[sy][sx] = [4]float64{(1 - fx) * (1 - fy), fx * (1 - fy), (1 - fx) * fy, fx * fy}
		}
	}
	return w
}()

// coverageSpans are the subsample indices along one axis of the cells before the first texel center, between two centers, and after the last one.
var coverageSpans = [3][]int{{2, 3}, {0, 1, 2, 3}, {0, 1}}

// alphaCoverage keeps the alpha-tested coverage of every mip level at the base level's (Castaño, "Computing Alpha Mipmaps"): averaging alpha makes thin opaque features of cutout textures (foliage, fences, hair cards) fall below the cutoff and vanish with distance, so each box-filtered level gets its alpha scaled until the share of its bilinearly filtered alpha passing the test matches the base level's. Coverage is measured on 4x4 bilinear samples per texel footprint, as a linearly filtered sampler reconstructs the texture, rather than on the texels themselves: a uniform scale cannot split texels of equal alpha, and a texel just at the cutoff passes a point test but almost nothing once filtered.
type alphaCoverage struct {
	// ref is the cutoff in 8-bit alpha units (cutoff * 255).
	ref float64
	// share is the fraction of base level samples that pass the test.
	share float64
	// hist counts the samples of a level by the smallest scale bucket that lets them pass, reused across levels.
	hist []int32
}

// newAlphaCoverage measures the share of base level samples (tightly packed RGBA8 of w x h, so bpp must be 4) that pass an alpha test at cutoff. It reports false when coverage preservation does not apply: bpp is not 4, cutoff is outside (0, 1], or no sample passes.
func newAlphaCoverage(level0 []byte, w, h, bpp int, cutoff float32) (*alphaCoverage, bool) {
	if bpp != 4 || !(cutoff > 0 && cutoff <= 1) || w <= 0 || h <= 0 || len(level0) < w*h*4 {
		return nil, false
	}
	c := &alphaCoverage{ref: float64(cutoff) * 255}
	passing := 0
	forEachAlphaCell(level0, w, h, func(cell [4]float64, xs, ys []int) {
		lo, hi := min(cell[0], cell[1], cell[2], cell[3]), max(cell[0], cell[1], cell[2], cell[3])
		switch {
		case hi < c.ref:
			// No blend of the corners reaches the cutoff.
		case lo >= c.ref:
			passing += len(xs) * len(ys)
		default:
			for _, sy := range ys {
				for _, sx := range xs {
					if blend(cell, coverageWeights[sy][sx]) >= c.ref {
						passing++
					}
				}
			}
		}
	})
	if passing == 0 {
		return nil, false
	}
	c.share = float64(passing) / float64(w*h*coverageSubsamples*coverageSubsamples)
	return c, true
}

// forEachAlphaCell calls fn for every cell between neighboring texel centers of px (tightly packed RGBA8 of w x h), including the half-texel cells along the edges, as a clamp-to-edge linear sampler reconstructs the texture: with the alphas of its top-left, top-right, bottom-left and bottom-right texels and the subsample columns xs and rows ys (indices into coverageWeights) that fall inside it.
func forEachAlphaCell(px []byte, w, h int, fn func(cell [4]float64, xs, ys []int)) {
	row := w * 4
	span := func(c, n int) []int {
		switch {
		case c < 0:
			return coverageSpans[0]
		case c == n-1:
			return coverageSpans[2]
		}
		return coverageSpans[1]
	}
	for cy := -1; cy < h; cy++ {
		y0, y1 := max(cy, 0), min(cy+1, h-1)
		ys := span(cy, h)
		for cx := -1; cx < w; cx++ {
			x0, x1 := max(cx, 0), min(cx+1, w-1)
			fn([4]float64{
				float64(px[y0*row+x0*4+3]),
				float64(px[y0*row+x1*4+3]),
				float64(px[y1*row+x0*4+3]),
				float64(px[y1*row+x1*4+3]),
			}, span(cx, w), ys)
		}
	}
}

// blend returns the bilinear blend of cell's corner alphas with weights. The float64 conversions round every product, so the result does not depend on whether the architecture fuses multiply-adds.
func blend(cell, weights [4]float64) float64 {
	return float64(cell[0]*weights[0]) + float64(cell[1]*weights[1]) + float64(cell[2]*weights[2]) + float64(cell[3]*weights[3])
}

// cellKnees holds what passScale needs of a cell for all its subsamples: the indices of its nonzero corners from the brightest alpha down, and the scale at which each of them saturates at 255.
type cellKnees struct {
	order [4]int
	knee  [4]float64
	n     int
}

// newCellKnees sorts cell's nonzero corners from the brightest down and computes their saturation scales.
func newCellKnees(cell [4]float64) cellKnees {
	var k cellKnees
	k.order = [4]int{0, 1, 2, 3}
	for i := 1; i < 4; i++ {
		for j := i; j > 0 && cell[k.order[j]] > cell[k.order[j-1]]; j-- {
			k.order[j], k.order[j-1] = k.order[j-1], k.order[j]
		}
	}
	for _, i := range k.order {
		if cell[i] == 0 {
			break
		}
		k.knee[k.n] = 255 / cell[i]
		k.n++
	}
	return k
}

// passScale returns the smallest alpha scale s at which the bilinear blend of cell's corners, each scaled by s and clamped to 255, reaches ref, or +Inf when no scale does. weights are the blend weights of the corners and knees the cell's newCellKnees. The blend is piecewise linear in s, bending where each corner saturates, so it is solved one piece at a time from the brightest corner down.
func passScale(cell, weights [4]float64, knees *cellKnees, ref float64) float64 {
	// Below the next corner's saturation scale, the blend is saturated*255 + s*slope.
	saturated, slope := 0.0, blend(cell, weights)
	for k := range knees.n {
		if float64(saturated*255)+float64(knees.knee[k]*slope) >= ref {
			return (ref - float64(saturated*255)) / slope
		}
		i := knees.order[k]
		saturated += weights[i]
		slope -= float64(weights[i] * cell[i])
	}
	return math.Inf(1)
}

// fitScale returns the alpha scale, a multiple of 1/coverageScaleSteps, that brings the share of level's samples passing the test closest to the base level's: 1 when the unscaled alpha is as close as any scale, otherwise the higher of the two scales around the target when both are equally close.
func (c *alphaCoverage) fitScale(level []byte, w, h int) float64 {
	if c.hist == nil {
		c.hist = make([]int32, coverageBuckets)
	} else {
		clear(c.hist)
	}
	overflow := coverageBuckets - 1
	bucket := func(s float64) int {
		if b := math.Ceil(s * coverageScaleSteps); b < float64(overflow) {
			return int(b)
		}
		return overflow
	}
	forEachAlphaCell(level, w, h, func(cell [4]float64, xs, ys []int) {
		if cell[0] == cell[1] && cell[1] == cell[2] && cell[2] == cell[3] {
			// Every sample of a flat cell passes at the same scale.
			s := math.Inf(1)
			if cell[0] > 0 {
				s = c.ref / cell[0]
			}
			c.hist[bucket(s)] += int32(len(xs) * len(ys))
			return
		}
		knees := newCellKnees(cell)
		for _, sy := range ys {
			for _, sx := range xs {
				c.hist[bucket(passScale(cell, coverageWeights[sy][sx], &knees, c.ref))]++
			}
		}
	})
	// Turn the histogram into the number of samples passing at each scale k/coverageScaleSteps, and pick the scale whose count is closest to the base level's share.
	for k := 1; k < overflow; k++ {
		c.hist[k] += c.hist[k-1]
	}
	target := c.share * float64(w*h*coverageSubsamples*coverageSubsamples)
	dist := func(k int) float64 { return math.Abs(float64(c.hist[k]) - target) }
	best := coverageScaleSteps
	bestDist := dist(best)
	above := sort.Search(overflow, func(k int) bool { return float64(c.hist[k]) >= target })
	for _, k := range [2]int{above, above - 1} {
		if k >= 0 && k < overflow {
			if d := dist(k); d < bestDist {
				best, bestDist = k, d
			}
		}
	}
	return float64(best) / coverageScaleSteps
}

// remap returns the mip level to upload for level (tightly packed RGBA8 of w x h): level itself when its unscaled alpha already brings the share of samples passing the test closest to the base level's, otherwise level copied to dst (which must be as long as level, or nil to allocate one) with its alpha scaled to the closest share an alpha scale reaches.
func (c *alphaCoverage) remap(dst, level []byte, w, h int) []byte {
	scale := c.fitScale(level, w, h)
	if scale == 1 {
		return level
	}
	if dst == nil {
		dst = make([]byte, len(level))
	}
	var lut [256]byte
	for a := range lut {
		lut[a] = clampByte(int(math.Round(float64(a) * scale)))
	}
	copy(dst, level)
	for i := 3; i < len(dst); i += 4 {
		dst[i] = lut[dst[i]]
	}
	return dst
}
