package text

import (
	"math"
	"sync"
)

type sdfScratch struct {
	hDist    []int32
	floatBuf []float64
	v        []int
}

var sdfScratchPool = sync.Pool{
	New: func() any { return new(sdfScratch) },
}

// GenerateSDF converts a binary alpha mask into a deterministic single-channel
// signed-distance field. Distances are encoded into [0,255], with 128 at the
// contour and range pixels spanning the requested distance range.
func GenerateSDF(alpha []uint8, width, height, distanceRange int) []uint8 {
	if width <= 0 || height <= 0 || len(alpha) < width*height {
		return nil
	}
	if distanceRange <= 0 {
		distanceRange = 4
	}
	n := width * height
	out := make([]uint8, n)

	sc := sdfScratchPool.Get().(*sdfScratch)
	if cap(sc.hDist) < n {
		sc.hDist = make([]int32, n)
	} else {
		sc.hDist = sc.hDist[:n]
	}
	needFloat := 3*height + 1
	if cap(sc.floatBuf) < needFloat {
		sc.floatBuf = make([]float64, needFloat)
	} else {
		sc.floatBuf = sc.floatBuf[:needFloat]
	}
	if cap(sc.v) < height {
		sc.v = make([]int, height)
	} else {
		sc.v = sc.v[:height]
	}
	defer func() {
		if cap(sc.hDist) <= 1<<20 {
			sdfScratchPool.Put(sc)
		}
	}()

	// Pass 1: exact 1D horizontal distance to the opposite side of the contour,
	// capped at limit = min(distanceRange, width). Positive entries encode
	// inside pixels (distance to nearest outside pixel in the row); negative
	// entries encode outside pixels (negated distance to nearest inside pixel).
	limit := int32(min(distanceRange, width))
	hDist := sc.hDist
	anyInside := false
	anyOutside := false
	for y := 0; y < height; y++ {
		rowStart := y * width
		aRow := alpha[rowStart : rowStart+width]
		hRow := hDist[rowStart : rowStart+width]
		dIn, dOut := limit, limit
		for x := 0; x < width; x++ {
			if aRow[x] >= 128 {
				anyInside = true
				dIn = 0
				if dOut < limit {
					dOut++
				}
				hRow[x] = dOut
			} else {
				anyOutside = true
				dOut = 0
				if dIn < limit {
					dIn++
				}
				hRow[x] = -dIn
			}
		}
		dIn, dOut = limit, limit
		for x := width - 1; x >= 0; x-- {
			if hRow[x] > 0 {
				dIn = 0
				if dOut < limit {
					dOut++
				}
				if dOut < hRow[x] {
					hRow[x] = dOut
				}
			} else {
				dOut = 0
				if dIn < limit {
					dIn++
				}
				if dIn < -hRow[x] {
					hRow[x] = -dIn
				}
			}
		}
	}

	if !anyInside {
		for i := range out {
			out[i] = 1
		}
		return out
	}
	if !anyOutside {
		for i := range out {
			out[i] = 255
		}
		return out
	}

	// Pass 2: exact 1D vertical Felzenszwalb-Huttenlocher squared Euclidean
	// distance transform per column, once for distance to outside (read by
	// inside pixels) and once for distance to inside (read by outside pixels).
	distRangeF := float64(distanceRange)
	maxDistSq := distRangeF * distRangeF

	fOut := sc.floatBuf[:height]
	fIn := sc.floatBuf[height : 2*height]
	z := sc.floatBuf[2*height:]
	v := sc.v

	for x := 0; x < width; x++ {
		hasInside := false
		hasOutside := false
		for y := 0; y < height; y++ {
			hd := hDist[y*width+x]
			if hd > 0 {
				hasInside = true
				fIn[y] = 0
				if hd >= limit {
					fOut[y] = maxDistSq
				} else {
					d := float64(hd)
					fOut[y] = d * d
				}
			} else {
				hasOutside = true
				fOut[y] = 0
				ad := -hd
				if ad >= limit {
					fIn[y] = maxDistSq
				} else {
					d := float64(ad)
					fIn[y] = d * d
				}
			}
		}
		if hasInside {
			sdfColumnEDT(fOut, v, z, hDist, true, x, width, height, distRangeF, maxDistSq, out)
		}
		if hasOutside {
			sdfColumnEDT(fIn, v, z, hDist, false, x, width, height, distRangeF, maxDistSq, out)
		}
	}
	return out
}

func sdfColumnEDT(f []float64, v []int, z []float64, hDist []int32, wantInside bool, x, width, height int, distRangeF, maxDistSq float64, out []uint8) {
	k := -1
	for q := 0; q < height; q++ {
		fq := f[q]
		if fq >= maxDistSq {
			continue
		}
		if k < 0 {
			k = 0
			v[0] = q
			z[0] = -math.MaxFloat64
			z[1] = math.MaxFloat64
			continue
		}
		qf := float64(q)
		q2 := fq + qf*qf
		for {
			p := v[k]
			pf := float64(p)
			s := (q2 - (f[p] + pf*pf)) / float64(2*(q-p))
			if s > z[k] {
				k++
				v[k] = q
				z[k] = s
				z[k+1] = math.MaxFloat64
				break
			}
			k--
			if k < 0 {
				k = 0
				v[0] = q
				z[0] = -math.MaxFloat64
				z[1] = math.MaxFloat64
				break
			}
		}
	}

	if k < 0 {
		var fill uint8 = 1
		if wantInside {
			fill = 255
		}
		for q := 0; q < height; q++ {
			idx := q*width + x
			if (hDist[idx] > 0) == wantInside {
				out[idx] = fill
			}
		}
		return
	}

	k = 0
	for q := 0; q < height; q++ {
		idx := q*width + x
		if (hDist[idx] > 0) != wantInside {
			continue
		}
		qf := float64(q)
		for z[k+1] < qf {
			k++
		}
		p := v[k]
		dq := float64(q - p)
		d2 := dq*dq + f[p]
		var val int
		if d2 >= maxDistSq {
			if wantInside {
				val = 255
			} else {
				val = 1
			}
		} else {
			delta := int((math.Sqrt(d2) / distRangeF) * 127)
			if wantInside {
				val = 128 + delta
				if val > 255 {
					val = 255
				}
			} else {
				val = 128 - delta
				if val < 0 {
					val = 0
				}
			}
		}
		out[idx] = uint8(val)
	}
}
