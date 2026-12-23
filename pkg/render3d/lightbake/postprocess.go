package lightbake

import (
	"image"
	"math"
	"runtime"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func pow16f32(x float32) float32 {
	x2 := x * x
	x4 := x2 * x2
	x8 := x4 * x4
	return x8 * x8
}

func parallelRows(h int, fn func(y0, y1 int)) {
	workers := runtime.GOMAXPROCS(0)
	if workers <= 1 || h < 16 {
		fn(0, h)
		return
	}
	nWorkers := min(workers, h)
	var wg sync.WaitGroup
	wg.Add(nWorkers)
	for wi := range nWorkers {
		y0 := wi * h / nWorkers
		y1 := (wi + 1) * h / nWorkers
		go func(lo, hi int) {
			defer wg.Done()
			fn(lo, hi)
		}(y0, y1)
	}
	wg.Wait()
}

// denoiseATrous applies an edge-stopping à-trous wavelet filter guided by chart ID, world normal,
// and world position so corners and separate charts never bleed while Monte Carlo noise is smoothed.
func denoiseATrous(src []math3d.Vec3, gb []texelSample, w, h, iterations int) []math3d.Vec3 {
	if iterations <= 0 || w <= 0 || h <= 0 {
		return src
	}
	kernel := [5]float32{1.0 / 16.0, 1.0 / 4.0, 3.0 / 8.0, 1.0 / 4.0, 1.0 / 16.0}
	cur := make([]math3d.Vec3, len(src))
	copy(cur, src)
	next := make([]math3d.Vec3, len(src))

	const (
		sigmaColorSq float32 = 0.65
		sigmaPosSq   float32 = 0.50
		inv2ColSq    float64 = -1.0 / float64(2*sigmaColorSq)
	)

	for iter := range iterations {
		step := 1 << iter
		inv2PosSq := -1.0 / float64(2*sigmaPosSq*float32(step*step))
		parallelRows(h, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				rowOff := y * w
				for x := range w {
					idx := rowOff + x
					center := &gb[idx]
					if center.priority == 0 {
						next[idx] = cur[idx]
						continue
					}
					cCol := cur[idx]
					cPos := center.worldPos
					cNorm := center.normal
					cChart := center.chartID
					var sum math3d.Vec3
					var wSum float32
					for ky := -2; ky <= 2; ky++ {
						ny := y + ky*step
						if ny < 0 || ny >= h {
							continue
						}
						wkY := kernel[ky+2]
						nRowOff := ny * w
						for kx := -2; kx <= 2; kx++ {
							nx := x + kx*step
							if nx < 0 || nx >= w {
								continue
							}
							nIdx := nRowOff + nx
							nbr := &gb[nIdx]
							if nbr.priority == 0 || nbr.chartID != cChart {
								continue
							}
							ndot := cNorm.Dot(nbr.normal)
							if ndot <= 0 {
								continue
							}
							wN := pow16f32(ndot)
							if wN == 0 {
								continue
							}
							wK := wkY * kernel[kx+2]
							dp := cPos.Sub(nbr.worldPos)
							wP := float32(math.Exp(float64(dp.LenSq()) * inv2PosSq))
							nCol := cur[nIdx]
							dc := cCol.Sub(nCol)
							wC := float32(math.Exp(float64(dc.LenSq()) * inv2ColSq))
							weight := wK * wN * wP * wC
							sum.X += nCol.X * weight
							sum.Y += nCol.Y * weight
							sum.Z += nCol.Z * weight
							wSum += weight
						}
					}
					if wSum > 1e-8 {
						invW := 1 / wSum
						next[idx] = math3d.Vec3{X: sum.X * invW, Y: sum.Y * invW, Z: sum.Z * invW}
					} else {
						next[idx] = cCol
					}
				}
			}
		})
		cur, next = next, cur
	}
	return cur
}

// denoiseBilateral applies a 5x5 edge-stopping bilateral filter guided by chart ID, world normal,
// and world position.
func denoiseBilateral(src []math3d.Vec3, gb []texelSample, w, h int) []math3d.Vec3 {
	if w <= 0 || h <= 0 {
		return src
	}
	out := make([]math3d.Vec3, len(src))
	const (
		sigmaSpatialSq float32 = 2.0
		sigmaColorSq   float32 = 0.20
		sigmaPosSq     float32 = 0.50
		inv2ColSq      float64 = -1.0 / float64(2*sigmaColorSq)
		inv2PosSq      float64 = -1.0 / float64(2*sigmaPosSq)
	)
	var spatialWeights [5][5]float32
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			d2 := float32(dx*dx + dy*dy)
			spatialWeights[dy+2][dx+2] = float32(math.Exp(-float64(d2) / float64(2*sigmaSpatialSq)))
		}
	}
	parallelRows(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			rowOff := y * w
			for x := range w {
				idx := rowOff + x
				center := &gb[idx]
				if center.priority == 0 {
					out[idx] = src[idx]
					continue
				}
				cCol := src[idx]
				cPos := center.worldPos
				cNorm := center.normal
				cChart := center.chartID
				var sum math3d.Vec3
				var wSum float32
				for dy := -2; dy <= 2; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					nRowOff := ny * w
					swRow := &spatialWeights[dy+2]
					for dx := -2; dx <= 2; dx++ {
						nx := x + dx
						if nx < 0 || nx >= w {
							continue
						}
						nIdx := nRowOff + nx
						nbr := &gb[nIdx]
						if nbr.priority == 0 || nbr.chartID != cChart {
							continue
						}
						ndot := cNorm.Dot(nbr.normal)
						if ndot <= 0 {
							continue
						}
						wN := pow16f32(ndot)
						if wN == 0 {
							continue
						}
						dp := cPos.Sub(nbr.worldPos)
						wP := float32(math.Exp(float64(dp.LenSq()) * inv2PosSq))
						nCol := src[nIdx]
						dc := cCol.Sub(nCol)
						wC := float32(math.Exp(float64(dc.LenSq()) * inv2ColSq))
						weight := swRow[dx+2] * wN * wP * wC
						sum.X += nCol.X * weight
						sum.Y += nCol.Y * weight
						sum.Z += nCol.Z * weight
						wSum += weight
					}
				}
				if wSum > 1e-8 {
					invW := 1 / wSum
					out[idx] = math3d.Vec3{X: sum.X * invW, Y: sum.Y * invW, Z: sum.Z * invW}
				} else {
					out[idx] = cCol
				}
			}
		}
	})
	return out
}

// dilateAtlas expands valid texel values outward into empty gutter texels over passes iterations
// (8-connected neighborhood average) so bilinear texture filtering never reads black gutter pixels.
func dilateAtlas(irr []math3d.Vec3, dirBuf []math3d.Vec3, dirCoh []float32, valid []bool, w, h, passes int) {
	if passes <= 0 || w <= 0 || h <= 0 {
		return
	}
	n := w * h
	hasDir := len(dirBuf) == len(irr) && len(dirCoh) == len(irr)
	curValid := make([]bool, len(valid))
	copy(curValid, valid)
	queued := make([]bool, n)

	// Collect initial frontier: invalid pixels adjacent (8-connected) to at least one valid pixel.
	var frontier []int
	for y := range h {
		rowOff := y * w
		for x := range w {
			idx := rowOff + x
			if !curValid[idx] {
				continue
			}
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				nRowOff := ny * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					nIdx := nRowOff + nx
					if !curValid[nIdx] && !queued[nIdx] {
						queued[nIdx] = true
						frontier = append(frontier, nIdx)
					}
				}
			}
		}
	}
	if len(frontier) == 0 {
		return
	}

	var nextFrontier []int
	var fIrr []math3d.Vec3
	var fDir []math3d.Vec3
	var fCoh []float32

	for pass := range passes {
		m := len(frontier)
		if m == 0 {
			break
		}
		if cap(fIrr) < m {
			fIrr = make([]math3d.Vec3, m)
		} else {
			fIrr = fIrr[:m]
		}
		if hasDir {
			if cap(fDir) < m {
				fDir = make([]math3d.Vec3, m)
				fCoh = make([]float32, m)
			} else {
				fDir = fDir[:m]
				fCoh = fCoh[:m]
			}
		}

		for fi, idx := range frontier {
			y := idx / w
			x := idx - y*w
			var sumIrr, sumDir math3d.Vec3
			var sumCoh float32
			count := 0
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				nRowOff := ny * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					nIdx := nRowOff + nx
					if !curValid[nIdx] {
						continue
					}
					sumIrr.X += irr[nIdx].X
					sumIrr.Y += irr[nIdx].Y
					sumIrr.Z += irr[nIdx].Z
					if hasDir {
						sumDir.X += dirBuf[nIdx].X
						sumDir.Y += dirBuf[nIdx].Y
						sumDir.Z += dirBuf[nIdx].Z
						sumCoh += dirCoh[nIdx]
					}
					count++
				}
			}
			inv := 1 / float32(count)
			fIrr[fi] = math3d.Vec3{X: sumIrr.X * inv, Y: sumIrr.Y * inv, Z: sumIrr.Z * inv}
			if hasDir {
				d := math3d.Vec3{X: sumDir.X * inv, Y: sumDir.Y * inv, Z: sumDir.Z * inv}
				if dl := d.Len(); dl > 1e-8 {
					invL := 1 / dl
					d = math3d.Vec3{X: d.X * invL, Y: d.Y * invL, Z: d.Z * invL}
				}
				fDir[fi] = d
				fCoh[fi] = sumCoh * inv
			}
		}

		// Commit pass results synchronously.
		for fi, idx := range frontier {
			irr[idx] = fIrr[fi]
			if hasDir {
				dirBuf[idx] = fDir[fi]
				dirCoh[idx] = fCoh[fi]
			}
			curValid[idx] = true
		}

		if pass+1 == passes {
			break
		}
		nextFrontier = nextFrontier[:0]
		for _, idx := range frontier {
			y := idx / w
			x := idx - y*w
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				nRowOff := ny * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					nIdx := nRowOff + nx
					if !curValid[nIdx] && !queued[nIdx] {
						queued[nIdx] = true
						nextFrontier = append(nextFrontier, nIdx)
					}
				}
			}
		}
		frontier, nextFrontier = nextFrontier, frontier
	}
}

// encodeDirectionalImage packs L1 SH dominant direction (XYZ in [-1, 1] -> RGB [0, 255]) and
// directionality coherence ([0, 1] -> A [0, 255]) into a straight-alpha *image.NRGBA.
func encodeDirectionalImage(dir []math3d.Vec3, coh []float32, w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	toByte := func(v float32) uint8 {
		if !isFinite32(v) {
			return 0
		}
		v = math3d.Clamp(v, 0, 1)
		return uint8(math.Round(float64(v) * 255))
	}
	for y := range h {
		for x := range w {
			idx := y*w + x
			d := dir[idx]
			if l := d.Len(); l > 1e-8 {
				d = d.Scale(1 / l)
			} else {
				d = math3d.Vec3{Y: 1}
			}
			off := img.PixOffset(x, y)
			img.Pix[off+0] = toByte(d.X*0.5 + 0.5)
			img.Pix[off+1] = toByte(d.Y*0.5 + 0.5)
			img.Pix[off+2] = toByte(d.Z*0.5 + 0.5)
			img.Pix[off+3] = toByte(coh[idx])
		}
	}
	return img
}

// dilateShadowmask expands valid 4-channel shadowmask visibility texels outward into empty gutter texels over passes iterations so bilinear texture filtering never bleeds black across chart seams.
func dilateShadowmask(mask [][4]float32, valid []bool, w, h, passes int) {
	if passes <= 0 || w <= 0 || h <= 0 || len(mask) != w*h || len(valid) != w*h {
		return
	}
	n := w * h
	curValid := make([]bool, n)
	copy(curValid, valid)
	queued := make([]bool, n)

	var frontier []int
	for y := range h {
		rowOff := y * w
		for x := range w {
			idx := rowOff + x
			if !curValid[idx] {
				continue
			}
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				nRowOff := ny * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					nIdx := nRowOff + nx
					if !curValid[nIdx] && !queued[nIdx] {
						queued[nIdx] = true
						frontier = append(frontier, nIdx)
					}
				}
			}
		}
	}
	if len(frontier) == 0 {
		return
	}

	var nextFrontier []int
	var fMask [][4]float32
	for pass := range passes {
		m := len(frontier)
		if m == 0 {
			break
		}
		if cap(fMask) < m {
			fMask = make([][4]float32, m)
		} else {
			fMask = fMask[:m]
		}
		for fi, idx := range frontier {
			y := idx / w
			x := idx - y*w
			var sum [4]float32
			count := 0
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				nRowOff := ny * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					nIdx := nRowOff + nx
					if !curValid[nIdx] {
						continue
					}
					sum[0] += mask[nIdx][0]
					sum[1] += mask[nIdx][1]
					sum[2] += mask[nIdx][2]
					sum[3] += mask[nIdx][3]
					count++
				}
			}
			inv := 1 / float32(count)
			fMask[fi] = [4]float32{sum[0] * inv, sum[1] * inv, sum[2] * inv, sum[3] * inv}
		}
		for fi, idx := range frontier {
			mask[idx] = fMask[fi]
			curValid[idx] = true
		}
		if pass+1 == passes {
			break
		}
		nextFrontier = nextFrontier[:0]
		for _, idx := range frontier {
			y := idx / w
			x := idx - y*w
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				nRowOff := ny * w
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					nIdx := nRowOff + nx
					if !curValid[nIdx] && !queued[nIdx] {
						queued[nIdx] = true
						nextFrontier = append(nextFrontier, nIdx)
					}
				}
			}
		}
		frontier, nextFrontier = nextFrontier, frontier
	}
}

// encodeShadowmaskImage packs 4-channel linear static shadow visibility ([0, 1] -> [0, 255]) into a straight-alpha *image.NRGBA.
func encodeShadowmaskImage(mask [][4]float32, w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	toByte := func(v float32) uint8 {
		if !isFinite32(v) {
			return 255
		}
		v = math3d.Clamp(v, 0, 1)
		return uint8(math.Round(float64(v) * 255))
	}
	for y := range h {
		for x := range w {
			idx := y*w + x
			off := img.PixOffset(x, y)
			m := mask[idx]
			img.Pix[off+0] = toByte(m[0])
			img.Pix[off+1] = toByte(m[1])
			img.Pix[off+2] = toByte(m[2])
			img.Pix[off+3] = toByte(m[3])
		}
	}
	return img
}
