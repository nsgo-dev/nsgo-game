package lights2d

import (
	"image"
	"image/color"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// ShadowFilter selects how 2D shadow edges are filtered when sampling 1D
// shadow-distance maps.
type ShadowFilter uint8

const (
	// ShadowFilterNone disables PCF shadow-map filtering (default).
	// Scene.Draw uses crisp visibility polygons (or legacy ShadowSoftness
	// multi-sample offsets); NormalSprite uses crisp 1-tap shadow-map lookup.
	ShadowFilterNone ShadowFilter = iota
	// ShadowFilterPCF5 applies a 5-tap weighted Percentage-Closer Filter over a
	// 1D shadow-distance map for smooth, artifact-free penumbra edges.
	ShadowFilterPCF5
	// ShadowFilterPCF13 applies a 13-tap Gaussian-weighted Percentage-Closer
	// Filter over a 1D shadow-distance map for wide, ultra-smooth penumbras.
	ShadowFilterPCF13
)

// String returns "none", "pcf5", or "pcf13".
func (f ShadowFilter) String() string {
	switch f {
	case ShadowFilterPCF5:
		return "pcf5"
	case ShadowFilterPCF13:
		return "pcf13"
	default:
		return "none"
	}
}

const (
	// shadowMapWidth is the texel resolution of each 1D polar or linear
	// shadow-distance map row (1024 texels = 0.35° angular precision, 4 KB/row).
	shadowMapWidth = 1024
	// maxCPUShadowFallbackDim caps the offscreen raster size used by the
	// deterministic CPU fallback on nsgo_noshader builds to prevent OOM.
	maxCPUShadowFallbackDim = 1024
	// minShadowSmooth and maxShadowSmooth bound effectiveShadowFilterSmooth.
	minShadowSmooth = 0.1
	maxShadowSmooth = 16.0
)

var (
	polarLUTOnce sync.Once
	polarCosLUT  [shadowMapWidth]float64
	polarSinLUT  [shadowMapWidth]float64

	pointShadowShaderOnce sync.Once
	pointShadowShaderProg *core.ShaderProgram
	pointShadowShaderErr  error

	dirShadowShaderOnce sync.Once
	dirShadowShaderProg *core.ShaderProgram
	dirShadowShaderErr  error

	whitePixelOnce sync.Once
	whitePixelSrc  core.ImageSource

	// Normalized symmetric weights for PCF5 (k = -2..+2) and PCF13 (k = -6..+6).
	pcf5Weights  = [5]float64{0.13, 0.22, 0.30, 0.22, 0.13}
	pcf13Weights = [13]float64{
		0.010831, 0.024437, 0.047552, 0.079805, 0.115517, 0.144215,
		0.155286,
		0.144215, 0.115517, 0.079805, 0.047552, 0.024437, 0.010831,
	}
)

func ensurePolarLUT() {
	polarLUTOnce.Do(func() {
		invW := twoPi / float64(shadowMapWidth)
		for k := range shadowMapWidth {
			ang := -math.Pi + (float64(k)+0.5)*invW
			s, c := math.Sincos(ang)
			polarCosLUT[k] = c
			polarSinLUT[k] = s
		}
	})
}

func defaultWhitePixelSource() core.ImageSource {
	whitePixelOnce.Do(func() {
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.SetRGBA(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		whitePixelSrc = core.ImageSource{
			Pixels:  img,
			Version: 1,
			Frozen:  true,
			Size:    core.Size{Width: 1, Height: 1},
		}
	})
	return whitePixelSrc
}

// effectiveShadowFilter normalizes unknown enum values to ShadowFilterNone.
func effectiveShadowFilter(f ShadowFilter) ShadowFilter {
	switch f {
	case ShadowFilterPCF5, ShadowFilterPCF13:
		return f
	default:
		return ShadowFilterNone
	}
}

// effectiveShadowFilterSmooth returns the PCF tap step in texels, defaulting
// non-positive or non-finite values to 1.0.
func effectiveShadowFilterSmooth(smooth float32) float32 {
	if !isFinite32(smooth) || smooth <= 0 {
		return 1.0
	}
	if smooth < minShadowSmooth {
		return minShadowSmooth
	}
	if smooth > maxShadowSmooth {
		return maxShadowSmooth
	}
	return smooth
}

func polarShadowBias(reach float64) float64 {
	if !isFinite64(reach) || reach <= 0 {
		return 0.001
	}
	b := 0.5 / reach
	if b < 0.0005 {
		return 0.0005
	}
	if b > 0.003 {
		return 0.003
	}
	return b
}

func dirShadowStepTexels(smooth float32, invPSpan float64) float32 {
	s := float64(effectiveShadowFilterSmooth(smooth))
	step := s * invPSpan * float64(shadowMapWidth)
	if !isFinite64(step) || step < 0.25 {
		return 0.25
	}
	const maxStep = float64(shadowMapWidth) / 16.0
	if step > maxStep {
		return float32(maxStep)
	}
	return float32(step)
}

func dirShadowBias(fSpan float64) float64 {
	if !isFinite64(fSpan) || fSpan <= 0 {
		return 0.001
	}
	b := 0.5 / fSpan
	const minBias = 4.0 / 65535.0
	if b < minBias {
		return minBias
	}
	if b > 0.003 {
		return 0.003
	}
	return b
}

// encodeDist16 packs a normalized distance d in [0, 1] into a 16-bit RG8 RGBA
// texel with A=255 (premultiplied-safe).
func encodeDist16(d float64) color.RGBA {
	v := uint16(math.Round(clamp01(d) * 65535.0))
	return color.RGBA{
		R: uint8(v >> 8),
		G: uint8(v & 0xff),
		B: 0,
		A: 255,
	}
}

// decodeDist16 unpacks a 16-bit RG8 normalized distance in [0, 1].
func decodeDist16(r, g uint8) float64 {
	return float64(uint16(r)<<8|uint16(g)) / 65535.0
}

// polarShadowRow holds a single 1D polar shadow-distance row (normalized to
// [0, 1] over reach) for a point/spot light.
type polarShadowRow struct {
	dist  [shadowMapWidth]float64
	reach float64
	bias  float64
}

// buildPolarShadowRow rasterizes occluder segments into a 1D polar shadow map
// centered at (lx, ly) with maximum reach. Each bin k represents ray angle
// -pi + (k + 0.5) * 2*pi / shadowMapWidth.
func buildPolarShadowRow(lx, ly, reach float64, segs []seg64) polarShadowRow {
	ensurePolarLUT()
	row := polarShadowRow{
		reach: reach,
		bias:  polarShadowBias(reach),
	}
	for k := range shadowMapWidth {
		row.dist[k] = 1.0
	}
	if !isFinite64(lx) || !isFinite64(ly) || !isFinite64(reach) || reach <= 0 || len(segs) == 0 {
		return row
	}

	invReach := 1.0 / reach
	reachSq := reach * reach
	const binsPerRad = float64(shadowMapWidth) / twoPi

	for _, s := range segs {
		if !s.blocksPoint(lx, ly) {
			continue
		}
		ax := s.ax - lx
		ay := s.ay - ly
		bx := s.bx - lx
		by := s.by - ly

		// Reject segments whose closest point to the light exceeds reach.
		sx, sy := bx-ax, by-ay
		segLenSq := sx*sx + sy*sy
		if segLenSq < 1e-18 {
			continue
		}
		tClose := clamp01(-(ax*sx + ay*sy) / segLenSq)
		cx := ax + tClose*sx
		cy := ay + tClose*sy
		closestSq := cx*cx + cy*cy
		if closestSq >= reachSq {
			continue
		}

		cross := ax*by - ay*bx
		if math.Abs(cross) < 1e-9 {
			// Segment is collinear with the light center. If the light sits
			// directly on the segment (closestSq ~ 0), block the ray directions
			// pointing along the segment; otherwise a purely radial segment has
			// zero angular width.
			if closestSq < 1e-12 {
				if ax*ax+ay*ay > 1e-12 {
					ang := math.Atan2(ay, ax)
					bin := polarAngleToBin(ang)
					row.dist[bin] = 0
				}
				if bx*bx+by*by > 1e-12 {
					ang := math.Atan2(by, bx)
					bin := polarAngleToBin(ang)
					row.dist[bin] = 0
				}
			}
			continue
		}

		a0 := math.Atan2(ay, ax)
		a1 := math.Atan2(by, bx)
		delta := wrapAngle64(a1 - a0)
		if delta < 0 {
			ax, ay, bx, by = bx, by, ax, ay
			sx, sy = -sx, -sy
			a0, a1 = a1, a0
			delta = -delta
			cross = -cross
		}

		// Map angular interval [a0, a0 + delta] into bin indices wrapping across
		// the ±pi seam cleanly.
		f0 := (a0 + math.Pi) * binsPerRad
		f1 := f0 + delta*binsPerRad
		startBin := int(math.Floor(f0 - 0.5))
		endBin := int(math.Ceil(f1 - 0.5))
		if endBin-startBin >= shadowMapWidth {
			startBin = 0
			endBin = shadowMapWidth - 1
		}

		for i := startBin; i <= endBin; i++ {
			bin := i % shadowMapWidth
			if bin < 0 {
				bin += shadowMapWidth
			}
			dx := polarCosLUT[bin]
			dy := polarSinLUT[bin]
			denom := dx*sy - dy*sx
			if math.Abs(denom) <= 1e-12 {
				continue
			}
			invDenom := 1.0 / denom
			t := cross * invDenom
			if t < -1e-9 {
				continue
			}
			u := (ax*dy - ay*dx) * invDenom
			if u < -1e-6 || u > 1.0+1e-6 {
				continue
			}
			if t < 0 {
				t = 0
			}
			dNorm := t * invReach
			if dNorm < row.dist[bin] {
				row.dist[bin] = dNorm
			}
		}
	}
	return row
}

func polarAngleToBin(ang float64) int {
	u := (ang + math.Pi) / twoPi
	u -= math.Floor(u)
	bin := int(math.Floor(u * float64(shadowMapWidth)))
	if bin < 0 {
		return 0
	}
	if bin >= shadowMapWidth {
		return shadowMapWidth - 1
	}
	return bin
}

func writeRowToRGBA(img *image.RGBA, y int, dist *[shadowMapWidth]float64) {
	rowOff := y * img.Stride
	for x := range shadowMapWidth {
		c := encodeDist16(dist[x])
		off := rowOff + x*4
		img.Pix[off+0] = c.R
		img.Pix[off+1] = c.G
		img.Pix[off+2] = c.B
		img.Pix[off+3] = c.A
	}
}

func buildPolarShadowImage(row *polarShadowRow, version uint64) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, shadowMapWidth, 1))
	writeRowToRGBA(img, 0, &row.dist)
	return core.ImageSource{
		Pixels:  img,
		Version: version | 1,
		Frozen:  true,
		Size:    core.Size{Width: shadowMapWidth, Height: 1},
	}
}

func wrapBinIndex(idx int) int {
	r := idx % shadowMapWidth
	if r < 0 {
		r += shadowMapWidth
	}
	return r
}

// samplePolarShadowCPU evaluates polar 1D shadow visibility in [0, 1] at
// offset (dx, dy) = (px - lx, py - ly) with exact parity to the Kage shaders.
func samplePolarShadowCPU(row *polarShadowRow, dx, dy float64, filter ShadowFilter, smooth float32) float64 {
	dist := math.Hypot(dx, dy)
	if dist <= 1e-6 || row.reach <= 0 {
		return 1.0
	}
	fragDist := dist / row.reach
	if fragDist >= 1.0 {
		return 1.0
	}
	ang := math.Atan2(dy, dx)
	u := (ang + math.Pi) / twoPi
	u -= math.Floor(u)
	baseX := u * float64(shadowMapWidth)

	cmpBin := func(bin int) float64 {
		// Quantize through 16-bit RG8 so CPU matches GPU texel precision.
		c := encodeDist16(row.dist[wrapBinIndex(bin)])
		occDist := decodeDist16(c.R, c.G)
		if fragDist <= occDist+row.bias {
			return 1.0
		}
		return 0.0
	}

	filter = effectiveShadowFilter(filter)
	if filter == ShadowFilterNone {
		return cmpBin(int(math.Floor(baseX)))
	}

	sampleLinear := func(sx float64) float64 {
		shifted := sx - 0.5
		x0 := int(math.Floor(shifted))
		f := shifted - float64(x0)
		v0 := cmpBin(x0)
		v1 := cmpBin(x0 + 1)
		return v0 + (v1-v0)*f
	}

	step := float64(effectiveShadowFilterSmooth(smooth))
	if filter == ShadowFilterPCF5 {
		sum := 0.0
		for k := -2; k <= 2; k++ {
			sum += pcf5Weights[k+2] * sampleLinear(baseX+float64(k)*step)
		}
		return clamp01(sum)
	}
	sum := 0.0
	for k := -6; k <= 6; k++ {
		sum += pcf13Weights[k+6] * sampleLinear(baseX+float64(k)*step)
	}
	return clamp01(sum)
}

// dirShadowData holds a compact 2-row 1D linear shadow-distance map for a
// DirectionalLight traveling in direction (cosA, sinA).
type dirShadowData struct {
	fStart      [shadowMapWidth]float64
	fEnd        [shadowMapWidth]float64
	cosA, sinA  float64
	pMin, pMax  float64
	invPSpan    float64
	fMin, fMax  float64
	invFSpan    float64
	bias        float64
	maxDistNorm float64
}

// buildDirectionalShadowData projects occluder segments onto a 1D linear axis
// perpendicular to light travel direction (cosA, sinA) covering the world box
// [minX, maxX] x [minY, maxY].
func buildDirectionalShadowData(angle, maxDist float64, minX, minY, maxX, maxY float64, segs []seg64, clipDownwind bool) dirShadowData {
	sinA, cosA := math.Sincos(angle)
	// Light travel unit vector: dir = (cosA, sinA).
	// Perpendicular unit vector: perp = (-sinA, cosA).
	px, py := -sinA, cosA

	// Project target region corners onto perp and dir.
	corners := [4][2]float64{
		{minX, minY},
		{maxX, minY},
		{maxX, maxY},
		{minX, maxY},
	}
	bPMin, bPMax := math.Inf(1), math.Inf(-1)
	bFMin, bFMax := math.Inf(1), math.Inf(-1)
	for _, c := range corners {
		p := c[0]*px + c[1]*py
		f := c[0]*cosA + c[1]*sinA
		if p < bPMin {
			bPMin = p
		}
		if p > bPMax {
			bPMax = p
		}
		if f < bFMin {
			bFMin = f
		}
		if f > bFMax {
			bFMax = f
		}
	}

	pSpanRaw := bPMax - bPMin
	if pSpanRaw < 1.0 {
		pSpanRaw = 1.0
	}
	pPad := math.Max(24.0, 0.08*pSpanRaw)
	pMin := bPMin - pPad
	pMax := bPMax + pPad
	pSpan := pMax - pMin

	hasMaxDist := isFinite64(maxDist) && maxDist > 0
	fMin := bFMin
	fMax := bFMax

	// Expand forward range upwind to encompass relevant occluders so shadow
	// start/end coordinates fit inside [0, 1] with full 16-bit precision.
	for _, s := range segs {
		if !s.blocksDirection(cosA, sinA) {
			continue
		}
		pA := s.ax*px + s.ay*py
		pB := s.bx*px + s.by*py
		if math.Max(pA, pB) < pMin || math.Min(pA, pB) > pMax {
			continue
		}
		fA := s.ax*cosA + s.ay*sinA
		fB := s.bx*cosA + s.by*sinA
		segMinF := math.Min(fA, fB)
		segMaxF := math.Max(fA, fB)
		if clipDownwind && segMinF > bFMax {
			continue
		}
		if hasMaxDist && segMaxF < bFMin-maxDist {
			continue
		}
		if segMinF < fMin {
			fMin = segMinF
		}
		if !clipDownwind && segMaxF > fMax {
			fMax = segMaxF
		}
	}

	fSpanRaw := fMax - fMin
	if fSpanRaw < 1.0 {
		fSpanRaw = 1.0
	}
	fPad := math.Max(2.0, 0.02*fSpanRaw)
	fMin -= fPad
	fMax += fPad
	fSpan := fMax - fMin

	data := dirShadowData{
		cosA:     cosA,
		sinA:     sinA,
		pMin:     pMin,
		pMax:     pMax,
		invPSpan: 1.0 / pSpan,
		fMin:     fMin,
		fMax:     fMax,
		invFSpan: 1.0 / fSpan,
		bias:     dirShadowBias(fSpan),
	}
	if hasMaxDist {
		data.maxDistNorm = maxDist * data.invFSpan
	}
	for k := range shadowMapWidth {
		data.fStart[k] = 1.0
		data.fEnd[k] = 0.0
	}
	if len(segs) == 0 {
		return data
	}

	cellP := pSpan / float64(shadowMapWidth)
	invCellP := float64(shadowMapWidth) / pSpan

	for _, s := range segs {
		if !s.blocksDirection(cosA, sinA) {
			continue
		}
		pA := s.ax*px + s.ay*py
		pB := s.bx*px + s.by*py
		fA := s.ax*cosA + s.ay*sinA
		fB := s.bx*cosA + s.by*sinA
		if pA > pB {
			pA, pB = pB, pA
			fA, fB = fB, fA
		}
		if pB < pMin || pA > pMax {
			continue
		}
		segMinF := math.Min(fA, fB)
		segMaxF := math.Max(fA, fB)
		if clipDownwind && segMinF > bFMax {
			continue
		}
		if hasMaxDist && segMaxF < bFMin-maxDist {
			continue
		}

		dp := pB - pA
		c0 := int(math.Floor((pA-pMin)*invCellP - 0.5))
		c1 := int(math.Ceil((pB-pMin)*invCellP - 0.5))
		if c0 < 0 {
			c0 = 0
		}
		if c1 >= shadowMapWidth {
			c1 = shadowMapWidth - 1
		}
		for k := c0; k <= c1; k++ {
			pk := pMin + (float64(k)+0.5)*cellP
			if dp > 1e-9 {
				if pk < pA-1e-9 || pk > pB+1e-9 {
					continue
				}
				t := clamp01((pk - pA) / dp)
				fk := fA + t*(fB-fA)
				if clipDownwind && fk > bFMax {
					continue
				}
				if hasMaxDist && fk < bFMin-maxDist {
					continue
				}
				fn := clamp01((fk - fMin) * data.invFSpan)
				if fn < data.fStart[k] {
					data.fStart[k] = fn
				}
				if fn > data.fEnd[k] {
					data.fEnd[k] = fn
				}
			} else if math.Abs(pk-pA) <= cellP*0.5+1e-9 {
				fLo := segMinF
				fHi := segMaxF
				if clipDownwind && fHi > bFMax {
					fHi = bFMax
				}
				if fLo <= fHi {
					fnLo := clamp01((fLo - fMin) * data.invFSpan)
					fnHi := clamp01((fHi - fMin) * data.invFSpan)
					if fnLo < data.fStart[k] {
						data.fStart[k] = fnLo
					}
					if fnHi > data.fEnd[k] {
						data.fEnd[k] = fnHi
					}
				}
			}
		}
	}

	return data
}

func buildDirectionalShadowImage(data *dirShadowData, version uint64) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, shadowMapWidth, 2))
	writeRowToRGBA(img, 0, &data.fStart)
	writeRowToRGBA(img, 1, &data.fEnd)
	return core.ImageSource{
		Pixels:  img,
		Version: version | 1,
		Frozen:  true,
		Size:    core.Size{Width: shadowMapWidth, Height: 2},
	}
}

// sampleDirectionalShadowCPU evaluates linear 1D directional shadow visibility
// in [0, 1] at world point (wx, wy), matching the Kage shaders.
func sampleDirectionalShadowCPU(data *dirShadowData, wx, wy float64, filter ShadowFilter, smooth float32) float64 {
	p := -wx*data.sinA + wy*data.cosA
	f := wx*data.cosA + wy*data.sinA
	u := (p - data.pMin) * data.invPSpan
	fNorm := (f - data.fMin) * data.invFSpan
	baseX := u * float64(shadowMapWidth)

	cmpBin := func(bin int) float64 {
		if bin < 0 || bin >= shadowMapWidth {
			return 1.0
		}
		cs := encodeDist16(data.fStart[bin])
		fStart := decodeDist16(cs.R, cs.G)
		if fStart >= 0.999 {
			return 1.0
		}
		if fNorm <= fStart+data.bias {
			return 1.0
		}
		if data.maxDistNorm > 0 {
			ce := encodeDist16(data.fEnd[bin])
			fEnd := decodeDist16(ce.R, ce.G)
			if fNorm > fEnd+data.maxDistNorm {
				return 1.0
			}
		}
		return 0.0
	}

	filter = effectiveShadowFilter(filter)
	if filter == ShadowFilterNone {
		return cmpBin(int(math.Floor(baseX)))
	}

	sampleLinear := func(sx float64) float64 {
		shifted := sx - 0.5
		x0 := int(math.Floor(shifted))
		frac := shifted - float64(x0)
		v0 := cmpBin(x0)
		v1 := cmpBin(x0 + 1)
		return v0 + (v1-v0)*frac
	}

	step := float64(dirShadowStepTexels(smooth, data.invPSpan))
	if filter == ShadowFilterPCF5 {
		sum := 0.0
		for k := -2; k <= 2; k++ {
			sum += pcf5Weights[k+2] * sampleLinear(baseX+float64(k)*step)
		}
		return clamp01(sum)
	}
	sum := 0.0
	for k := -6; k <= 6; k++ {
		sum += pcf13Weights[k+6] * sampleLinear(baseX+float64(k)*step)
	}
	return clamp01(sum)
}

// pointLightShadowKageSource renders a single point, spot, or cookie light with
// 1D polar shadow-distance map (image0) and optional cookie texture (image1),
// supporting ShadowFilterNone, ShadowFilterPCF5, and ShadowFilterPCF13 with
// seamless ±pi wrap-around.
const pointLightShadowKageSource = `package main

var RectOrigin vec2
var LightPosRadiusFalloff vec4
var LightColorScale vec4
var ConeParams vec4
var CookieParams vec4
var CookieOffset vec2
var ShadowParams vec4

func wrapAngle(a float) float {
	return a - 6.2831853*floor((a+3.14159265)/6.2831853)
}

func wrapIdx(idx float, w float) float {
	r := idx - w*floor(idx/w)
	if r < 0.0 || r >= w {
		r = 0.0
	}
	return r
}

func decodeDist16(tex vec4) float {
	return (tex.r*65280.0 + tex.g*255.0) / 65535.0
}

func cmpPolarBin(idx float, w float, fragDist float, bias float) float {
	tx := wrapIdx(idx, w) + 0.5
	occDist := decodeDist16(image0At(vec2(tx, 0.5)))
	if fragDist <= occDist+bias {
		return 1.0
	}
	return 0.0
}

func samplePolarLinear(sx float, w float, fragDist float, bias float) float {
	shifted := sx - 0.5
	x0 := floor(shifted)
	f := shifted - x0
	v0 := cmpPolarBin(x0, w, fragDist, bias)
	v1 := cmpPolarBin(x0+1.0, w, fragDist, bias)
	return mix(v0, v1, f)
}

func samplePolarShadow(dx float, dy float, reach float, mode float, smoothStep float, bias float) float {
	dist := sqrt(dx*dx + dy*dy)
	if dist <= 0.0001 || reach <= 0.0 {
		return 1.0
	}
	fragDist := dist / reach
	if fragDist >= 1.0 {
		return 1.0
	}
	w := image0Size().x
	ang := atan2(dy, dx)
	u := (ang + 3.14159265) / 6.2831853
	u = u - floor(u)
	baseX := u * w

	if mode < 0.5 {
		return cmpPolarBin(floor(baseX), w, fragDist, bias)
	}
	if mode < 1.5 {
		vis := 0.0
		vis = vis + 0.13*samplePolarLinear(baseX-2.0*smoothStep, w, fragDist, bias)
		vis = vis + 0.22*samplePolarLinear(baseX-1.0*smoothStep, w, fragDist, bias)
		vis = vis + 0.30*samplePolarLinear(baseX, w, fragDist, bias)
		vis = vis + 0.22*samplePolarLinear(baseX+1.0*smoothStep, w, fragDist, bias)
		vis = vis + 0.13*samplePolarLinear(baseX+2.0*smoothStep, w, fragDist, bias)
		return clamp(vis, 0.0, 1.0)
	}
	vis := 0.0
	vis = vis + 0.010831*samplePolarLinear(baseX-6.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.024437*samplePolarLinear(baseX-5.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.047552*samplePolarLinear(baseX-4.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.079805*samplePolarLinear(baseX-3.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.115517*samplePolarLinear(baseX-2.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.144215*samplePolarLinear(baseX-1.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.155286*samplePolarLinear(baseX, w, fragDist, bias)
	vis = vis + 0.144215*samplePolarLinear(baseX+1.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.115517*samplePolarLinear(baseX+2.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.079805*samplePolarLinear(baseX+3.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.047552*samplePolarLinear(baseX+4.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.024437*samplePolarLinear(baseX+5.0*smoothStep, w, fragDist, bias)
	vis = vis + 0.010831*samplePolarLinear(baseX+6.0*smoothStep, w, fragDist, bias)
	return clamp(vis, 0.0, 1.0)
}

func Fragment(dst vec4, pos vec2) vec4 {
	worldPos := RectOrigin + pos
	dxy := worldPos - LightPosRadiusFalloff.xy
	distSq := dot(dxy, dxy)
	reach := ShadowParams.w
	if reach <= 0.0 || distSq >= reach*reach {
		return vec4(0.0)
	}
	vis := samplePolarShadow(dxy.x, dxy.y, reach, ShadowParams.x, ShadowParams.y, ShadowParams.z)

	if ConeParams.w > 0.5 {
		// ShadowColor tint pass: tint occluded regions within light reach.
		r := LightPosRadiusFalloff.z
		if r <= 0.0 {
			r = reach
		}
		if distSq >= r*r {
			return vec4(0.0)
		}
		dist := sqrt(distSq)
		t := clamp(1.0-dist/r, 0.0, 1.0)
		atten := pow(t, LightPosRadiusFalloff.w)
		spread := ConeParams.y
		if spread > 0.0 && spread < 6.2831853 && dist > 0.0001 {
			halfSpread := spread * 0.5
			ang := atan2(dxy.y, dxy.x)
			diff := abs(wrapAngle(ang - ConeParams.x))
			if diff >= halfSpread {
				return vec4(0.0)
			}
			u := clamp(diff/halfSpread, 0.0, 1.0)
			atten = atten * (1.0 - u*u*(3.0-2.0*u))
		}
		a := clamp((1.0-vis)*atten*LightColorScale.a, 0.0, 1.0)
		return vec4(LightColorScale.rgb*a, a)
	}

	if ConeParams.z > 0.5 {
		// Textured cookie light pass.
		lx := dxy.x*CookieParams.z - dxy.y*CookieParams.w - CookieOffset.x
		ly := dxy.x*CookieParams.w + dxy.y*CookieParams.z - CookieOffset.y
		uv := vec2(lx*CookieParams.x+0.5, ly*CookieParams.y+0.5)
		if uv.x < 0.0 || uv.x > 1.0 || uv.y < 0.0 || uv.y > 1.0 {
			return vec4(0.0)
		}
		c := image1At(uv * image1Size())
		s := clamp(LightColorScale.a*vis, 0.0, 1.0)
		return vec4(c.rgb*LightColorScale.rgb*s, c.a*s)
	}

	radius := LightPosRadiusFalloff.z
	if radius <= 0.0 || distSq >= radius*radius {
		return vec4(0.0)
	}
	dist := sqrt(distSq)
	t := clamp(1.0-dist/radius, 0.0, 1.0)
	atten := pow(t, LightPosRadiusFalloff.w)

	spread := ConeParams.y
	if spread > 0.0 && spread < 6.2831853 && dist > 0.0001 {
		halfSpread := spread * 0.5
		ang := atan2(dxy.y, dxy.x)
		diff := abs(wrapAngle(ang - ConeParams.x))
		if diff >= halfSpread {
			return vec4(0.0)
		}
		u := clamp(diff/halfSpread, 0.0, 1.0)
		atten = atten * (1.0 - u*u*(3.0-2.0*u))
	}

	a := clamp(atten*LightColorScale.a*vis, 0.0, 1.0)
	return vec4(LightColorScale.rgb*a, a)
}
`

// dirLightShadowKageSource renders a single DirectionalLight with its 2-row 1D
// linear shadow-distance map (image0) using ShadowFilterNone, PCF5, or PCF13
// in a single GPU pass with zero offscreen viewport canvases.
const dirLightShadowKageSource = `package main

var RectOrigin vec2
var LightColorScale vec4
var DirProj vec4
var DirDepth vec4
var ShadowParams vec4

func decodeDist16(tex vec4) float {
	return (tex.r*65280.0 + tex.g*255.0) / 65535.0
}

func cmpDirBin(idx float, w float, fNorm float, bias float, maxDistNorm float) float {
	if idx < 0.0 || idx >= w {
		return 1.0
	}
	tx := idx + 0.5
	fStart := decodeDist16(image0At(vec2(tx, 0.5)))
	if fStart >= 0.999 {
		return 1.0
	}
	if fNorm <= fStart+bias {
		return 1.0
	}
	if maxDistNorm > 0.0 {
		fEnd := decodeDist16(image0At(vec2(tx, 1.5)))
		if fNorm > fEnd+maxDistNorm {
			return 1.0
		}
	}
	return 0.0
}

func sampleDirLinear(sx float, w float, fNorm float, bias float, maxDistNorm float) float {
	shifted := sx - 0.5
	x0 := floor(shifted)
	f := shifted - x0
	v0 := cmpDirBin(x0, w, fNorm, bias, maxDistNorm)
	v1 := cmpDirBin(x0+1.0, w, fNorm, bias, maxDistNorm)
	return mix(v0, v1, f)
}

func sampleDirShadow(u float, fNorm float, bias float, maxDistNorm float, mode float, smoothStep float) float {
	w := image0Size().x
	baseX := u * w
	if mode < 0.5 {
		return cmpDirBin(floor(baseX), w, fNorm, bias, maxDistNorm)
	}
	if mode < 1.5 {
		vis := 0.0
		vis = vis + 0.13*sampleDirLinear(baseX-2.0*smoothStep, w, fNorm, bias, maxDistNorm)
		vis = vis + 0.22*sampleDirLinear(baseX-1.0*smoothStep, w, fNorm, bias, maxDistNorm)
		vis = vis + 0.30*sampleDirLinear(baseX, w, fNorm, bias, maxDistNorm)
		vis = vis + 0.22*sampleDirLinear(baseX+1.0*smoothStep, w, fNorm, bias, maxDistNorm)
		vis = vis + 0.13*sampleDirLinear(baseX+2.0*smoothStep, w, fNorm, bias, maxDistNorm)
		return clamp(vis, 0.0, 1.0)
	}
	vis := 0.0
	vis = vis + 0.010831*sampleDirLinear(baseX-6.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.024437*sampleDirLinear(baseX-5.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.047552*sampleDirLinear(baseX-4.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.079805*sampleDirLinear(baseX-3.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.115517*sampleDirLinear(baseX-2.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.144215*sampleDirLinear(baseX-1.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.155286*sampleDirLinear(baseX, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.144215*sampleDirLinear(baseX+1.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.115517*sampleDirLinear(baseX+2.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.079805*sampleDirLinear(baseX+3.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.047552*sampleDirLinear(baseX+4.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.024437*sampleDirLinear(baseX+5.0*smoothStep, w, fNorm, bias, maxDistNorm)
	vis = vis + 0.010831*sampleDirLinear(baseX+6.0*smoothStep, w, fNorm, bias, maxDistNorm)
	return clamp(vis, 0.0, 1.0)
}

func Fragment(dst vec4, pos vec2) vec4 {
	worldPos := RectOrigin + pos
	p := -worldPos.x*DirProj.y + worldPos.y*DirProj.x
	f := worldPos.x*DirProj.x + worldPos.y*DirProj.y
	u := (p - DirProj.z) * DirProj.w
	fNorm := (f - DirDepth.x) * DirDepth.y
	vis := sampleDirShadow(u, fNorm, DirDepth.z, DirDepth.w, ShadowParams.x, ShadowParams.y)

	if ShadowParams.z > 0.5 {
		a := clamp((1.0-vis)*LightColorScale.a, 0.0, 1.0)
		return vec4(LightColorScale.rgb*a, a)
	}
	a := clamp(vis*LightColorScale.a, 0.0, 1.0)
	return vec4(LightColorScale.rgb*a, a)
}
`

func pointLightShadowShader() (*core.ShaderProgram, error) {
	pointShadowShaderOnce.Do(func() {
		pointShadowShaderProg, pointShadowShaderErr = core.CompileShader(pointLightShadowKageSource)
	})
	return pointShadowShaderProg, pointShadowShaderErr
}

func dirLightShadowShader() (*core.ShaderProgram, error) {
	dirShadowShaderOnce.Do(func() {
		dirShadowShaderProg, dirShadowShaderErr = core.CompileShader(dirLightShadowKageSource)
	})
	return dirShadowShaderProg, dirShadowShaderErr
}

// drawPointLightFiltered renders a point, spot, or cookie light using a 1D
// polar shadow-distance map and PCF5/PCF13 filtering on the GPU when shaders
// are available, or via a deterministic CPU fallback on nsgo_noshader builds.
// It returns false if the caller should fall back to the visibility-polygon
// path (for example, non-Pixels cookie textures on nsgo_noshader).
func drawPointLightFiltered(d *core.Drawing, l *Light, reach float32, lx0, ly0, lx1, ly1 float32, occs []Occluder, addComp core.CompositeOp, version uint64) bool {
	w := lx1 - lx0
	h := ly1 - ly0
	if w <= 0 || h <= 0 {
		return true
	}

	r64 := float64(reach)
	segs := appendOccluderSegmentsForMaskInBox(nil, occs, l.ShadowMask, float64(l.X)-r64, float64(l.Y)-r64, float64(l.X)+r64, float64(l.Y)+r64)
	row := buildPolarShadowRow(float64(l.X), float64(l.Y), r64, segs)

	filter := effectiveShadowFilter(l.ShadowFilter)
	smooth := effectiveShadowFilterSmooth(l.ShadowFilterSmooth)

	prog, err := pointLightShadowShader()
	if err == nil && prog != nil {
		shadowTex := buildPolarShadowImage(&row, version)
		drawPointLightFilteredGPU(d, prog, l, reach, lx0, ly0, w, h, shadowTex, filter, smooth, float32(row.bias), addComp)
		return true
	}
	if !l.Texture.Empty() && (l.Texture.Pixels == nil || l.Texture.Pixels.Rect.Empty()) {
		return false
	}
	drawPointLightFilteredCPU(d, l, reach, lx0, ly0, w, h, &row, filter, smooth, addComp, version)
	return true
}

func drawPointLightFilteredGPU(d *core.Drawing, prog *core.ShaderProgram, l *Light, reach, lx0, ly0, w, h float32, shadowTex core.ImageSource, filter ShadowFilter, smooth, bias float32, addComp core.CompositeOp) {
	lr, lg, lb, la := l.Color.Components()
	eff := la * float64(l.Intensity)
	if eff <= 0 {
		return
	}

	hasCookie := float32(0)
	cookieTex := defaultWhitePixelSource()
	var invCW, invCH, cookieOffX, cookieOffY float32
	cosNeg, sinNeg := float32(1), float32(0)
	if !l.Texture.Empty() {
		cw, ch := l.textureDimensions()
		if cw > 0 && ch > 0 {
			hasCookie = 1
			cookieTex = l.Texture
			invCW = 1.0 / cw
			invCH = 1.0 / ch
			cookieOffX, cookieOffY = l.effectiveTextureOffset()
			if isFinite32(l.ConeAngle) {
				sn, cs := math.Sincos(-float64(l.ConeAngle))
				cosNeg = float32(cs)
				sinNeg = float32(sn)
			}
		}
	}

	var coneAngle, coneSpread float32
	if l.isSpotlight() {
		coneAngle = l.ConeAngle
		coneSpread = l.ConeSpread
	}
	falloff := float32(l.effectiveFalloff())
	rad := l.Radius
	if !isFinite32(rad) || rad < 0 {
		rad = 0
	}

	makePaint := func(r, g, b, a, tintMode float32) core.ShaderPaint {
		u := core.Uniforms{
			"RectOrigin":            []float32{lx0, ly0},
			"LightPosRadiusFalloff": []float32{l.X, l.Y, rad, falloff},
			"LightColorScale":       []float32{r, g, b, a},
			"ConeParams":            []float32{coneAngle, coneSpread, hasCookie, tintMode},
			"CookieParams":          []float32{invCW, invCH, cosNeg, sinNeg},
			"CookieOffset":          []float32{cookieOffX, cookieOffY},
			"ShadowParams":          []float32{float32(filter), smooth, bias, reach},
		}
		return prog.Paint(u, shadowTex, cookieTex)
	}

	emitPasses := func(comp core.CompositeOp) {
		if comp == core.CompositeLighter && eff > 1.0 {
			rem := min(eff, 4.0)
			for rem > 1e-4 {
				step := min(rem, 1.0)
				d.DrawShader(makePaint(float32(lr), float32(lg), float32(lb), float32(step), 0), lx0, ly0, w, h)
				rem -= step
			}
		} else {
			d.DrawShader(makePaint(float32(lr), float32(lg), float32(lb), float32(eff), 0), lx0, ly0, w, h)
		}
	}

	switch l.Blend {
	case BlendSubtract:
		d.Save()
		d.BeginPath()
		d.Rect(lx0, ly0, w, h)
		d.Clip()
		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(lx0, ly0, w, h)

		d.SetComposite(core.CompositeLighter)
		emitPasses(core.CompositeLighter)

		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(lx0, ly0, w, h)
		d.Restore()
	case BlendMix:
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		emitPasses(core.CompositeSourceOver)
		d.Restore()
	default:
		d.Save()
		d.SetComposite(addComp)
		emitPasses(addComp)
		d.Restore()
	}

	// Optional colored shadow tint pass with smooth PCF penumbra.
	if sr, sg, sb, sa := l.ShadowColor.Components(); sa > 0 {
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		d.DrawShader(makePaint(float32(sr), float32(sg), float32(sb), float32(sa), 1), lx0, ly0, w, h)
		d.Restore()
	}
}

func fallbackRasterDims(w, h float32) (int, int) {
	rw := int(math.Ceil(float64(w)))
	rh := int(math.Ceil(float64(h)))
	if rw < 1 {
		rw = 1
	}
	if rh < 1 {
		rh = 1
	}
	if rw > maxCPUShadowFallbackDim || rh > maxCPUShadowFallbackDim {
		scale := float64(maxCPUShadowFallbackDim) / math.Max(float64(rw), float64(rh))
		rw = max(1, int(math.Round(float64(rw)*scale)))
		rh = max(1, int(math.Round(float64(rh)*scale)))
	}
	return rw, rh
}

// drawPointLightFilteredCPU is the deterministic CPU fallback used when shaders
// are unavailable (e.g., nsgo_noshader builds). It rasterizes the exact same 1D
// polar shadow map and PCF5/PCF13 kernel as the GPU path.
func drawPointLightFilteredCPU(d *core.Drawing, l *Light, reach, lx0, ly0, w, h float32, row *polarShadowRow, filter ShadowFilter, smooth float32, addComp core.CompositeOp, version uint64) {
	lr, lg, lb, la := l.Color.Components()
	eff := la * float64(l.Intensity)
	if eff <= 0 {
		return
	}
	rw, rh := fallbackRasterDims(w, h)
	scaleX := float64(w) / float64(rw)
	scaleY := float64(h) / float64(rh)

	hasCookie := !l.Texture.Empty() && l.Texture.Pixels != nil && !l.Texture.Pixels.Rect.Empty()
	var cw, ch, invCW, invCH, cookieOffX, cookieOffY float64
	cosNeg, sinNeg := 1.0, 0.0
	if hasCookie {
		cw32, ch32 := l.textureDimensions()
		if cw32 > 0 && ch32 > 0 {
			cw, ch = float64(cw32), float64(ch32)
			invCW, invCH = 1.0/cw, 1.0/ch
			tx32, ty32 := l.effectiveTextureOffset()
			cookieOffX, cookieOffY = float64(tx32), float64(ty32)
			if isFinite32(l.ConeAngle) {
				sinNeg, cosNeg = math.Sincos(-float64(l.ConeAngle))
			}
		} else {
			hasCookie = false
		}
	}

	isSpot := l.isSpotlight()
	halfSpread := float64(l.ConeSpread) * 0.5
	falloff := l.effectiveFalloff()
	r64 := float64(l.Radius)
	reach64 := float64(reach)
	if !isFinite64(r64) || r64 < 0 {
		r64 = 0
	}

	sr, sg, sb, sa := l.ShadowColor.Components()
	hasShadowColor := sa > 0

	var tintImg *image.RGBA
	if hasShadowColor {
		tintImg = image.NewRGBA(image.Rect(0, 0, rw, rh))
	}

	rasterPass := func(scale float64, buildTint bool, passVer uint64) core.ImageSource {
		litImg := image.NewRGBA(image.Rect(0, 0, rw, rh))
		for py := range rh {
			wy := float64(ly0) + (float64(py)+0.5)*scaleY
			dy := wy - float64(l.Y)
			rowOff := py * litImg.Stride
			for px := range rw {
				wx := float64(lx0) + (float64(px)+0.5)*scaleX
				dx := wx - float64(l.X)
				distSq := dx*dx + dy*dy
				if distSq >= reach64*reach64 {
					continue
				}
				vis := samplePolarShadowCPU(row, dx, dy, filter, smooth)

				if buildTint && hasShadowColor && vis < 1.0 {
					rad := r64
					if rad <= 0 {
						rad = reach64
					}
					if distSq < rad*rad {
						dist := math.Sqrt(distSq)
						atten := math.Pow(clamp01(1.0-dist/rad), falloff)
						if isSpot && dist > 1e-6 {
							diff := math.Abs(wrapAngle64(math.Atan2(dy, dx) - float64(l.ConeAngle)))
							if diff >= halfSpread {
								atten = 0
							} else {
								atten *= smoothstepCone(diff / halfSpread)
							}
						}
						ta := clamp01((1.0 - vis) * atten * sa)
						off := rowOff + px*4
						tintImg.Pix[off+0] = uint8(u8(sr * ta))
						tintImg.Pix[off+1] = uint8(u8(sg * ta))
						tintImg.Pix[off+2] = uint8(u8(sb * ta))
						tintImg.Pix[off+3] = uint8(u8(ta))
					}
				}

				if vis <= 0 {
					continue
				}

				if hasCookie {
					rx := dx*cosNeg - dy*sinNeg - cookieOffX
					ry := dx*sinNeg + dy*cosNeg - cookieOffY
					uvx := rx*invCW + 0.5
					uvy := ry*invCH + 0.5
					if uvx < 0 || uvx > 1 || uvy < 0 || uvy > 1 {
						continue
					}
					cp := l.Texture.Pixels
					cx := int(math.Floor(uvx * float64(cp.Rect.Dx())))
					cy := int(math.Floor(uvy * float64(cp.Rect.Dy())))
					if cx >= 0 && cx < cp.Rect.Dx() && cy >= 0 && cy < cp.Rect.Dy() {
						c := cp.RGBAAt(cp.Rect.Min.X+cx, cp.Rect.Min.Y+cy)
						s := clamp01(scale * vis)
						off := rowOff + px*4
						litImg.Pix[off+0] = uint8(u8((float64(c.R) / 255.0) * lr * s))
						litImg.Pix[off+1] = uint8(u8((float64(c.G) / 255.0) * lg * s))
						litImg.Pix[off+2] = uint8(u8((float64(c.B) / 255.0) * lb * s))
						litImg.Pix[off+3] = uint8(u8((float64(c.A) / 255.0) * s))
					}
					continue
				}

				if r64 <= 0 || distSq >= r64*r64 {
					continue
				}
				dist := math.Sqrt(distSq)
				atten := math.Pow(clamp01(1.0-dist/r64), falloff)
				if isSpot && dist > 1e-6 {
					diff := math.Abs(wrapAngle64(math.Atan2(dy, dx) - float64(l.ConeAngle)))
					if diff >= halfSpread {
						continue
					}
					atten *= smoothstepCone(diff / halfSpread)
				}
				a := clamp01(atten * scale * vis)
				off := rowOff + px*4
				litImg.Pix[off+0] = uint8(u8(lr * a))
				litImg.Pix[off+1] = uint8(u8(lg * a))
				litImg.Pix[off+2] = uint8(u8(lb * a))
				litImg.Pix[off+3] = uint8(u8(a))
			}
		}
		return core.ImageSource{
			Pixels:  litImg,
			Version: passVer | 1,
			Frozen:  true,
			Size:    core.Size{Width: core.Points(rw), Height: core.Points(rh)},
		}
	}

	emitCPUPasses := func(comp core.CompositeOp) {
		if comp == core.CompositeLighter && eff > 1.0 {
			rem := min(eff, 4.0)
			fullSrc := rasterPass(1.0, true, version)
			for rem >= 1.0-1e-4 {
				d.DrawImageIn(fullSrc, lx0, ly0, w, h)
				rem -= 1.0
			}
			if rem > 1e-4 {
				tailSrc := rasterPass(rem, false, version^0x3c3c3c3c)
				d.DrawImageIn(tailSrc, lx0, ly0, w, h)
			}
		} else {
			src := rasterPass(eff, true, version)
			d.DrawImageIn(src, lx0, ly0, w, h)
		}
	}

	switch l.Blend {
	case BlendSubtract:
		d.Save()
		d.BeginPath()
		d.Rect(lx0, ly0, w, h)
		d.Clip()
		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(lx0, ly0, w, h)

		d.SetComposite(core.CompositeLighter)
		emitCPUPasses(core.CompositeLighter)

		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(lx0, ly0, w, h)
		d.Restore()
	case BlendMix:
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		emitCPUPasses(core.CompositeSourceOver)
		d.Restore()
	default:
		d.Save()
		d.SetComposite(addComp)
		emitCPUPasses(addComp)
		d.Restore()
	}

	if tintImg != nil {
		tintSrc := core.ImageSource{
			Pixels:  tintImg,
			Version: (version ^ 0x5a5a5a5a) | 1,
			Frozen:  true,
			Size:    core.Size{Width: core.Points(rw), Height: core.Points(rh)},
		}
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		d.DrawImageIn(tintSrc, lx0, ly0, w, h)
		d.Restore()
	}
}

// drawDirectionalLightFiltered renders a DirectionalLight using a compact 2-row
// 1D linear shadow-distance map and PCF5/PCF13 filtering on the GPU when
// shaders are available, or via a deterministic CPU fallback on nsgo_noshader.
func drawDirectionalLightFiltered(d *core.Drawing, dl *DirectionalLight, bounds core.Bounds, segs []seg64, addComp core.CompositeOp, version uint64) {
	bx := float32(bounds.Origin.X)
	by := float32(bounds.Origin.Y)
	bw := float32(bounds.Size.Width)
	bh := float32(bounds.Size.Height)

	maxDist := float64(dl.MaxDistance)
	if !isFinite64(maxDist) || maxDist < 0 {
		maxDist = 0
	}
	data := buildDirectionalShadowData(float64(dl.Angle), maxDist, float64(bx), float64(by), float64(bx+bw), float64(by+bh), segs, true)
	filter := effectiveShadowFilter(dl.ShadowFilter)
	smooth := effectiveShadowFilterSmooth(dl.ShadowFilterSmooth)

	prog, err := dirLightShadowShader()
	if err == nil && prog != nil {
		shadowTex := buildDirectionalShadowImage(&data, version)
		drawDirectionalLightFilteredGPU(d, prog, dl, bx, by, bw, bh, &data, shadowTex, filter, smooth, addComp)
		return
	}
	drawDirectionalLightFilteredCPU(d, dl, bx, by, bw, bh, &data, filter, smooth, addComp, version)
}

func drawDirectionalLightFilteredGPU(d *core.Drawing, prog *core.ShaderProgram, dl *DirectionalLight, bx, by, bw, bh float32, data *dirShadowData, shadowTex core.ImageSource, filter ShadowFilter, smooth float32, addComp core.CompositeOp) {
	lr, lg, lb, la := dl.Color.Components()
	eff := la * float64(dl.Energy)
	if eff <= 0 {
		return
	}

	stepTexels := dirShadowStepTexels(smooth, data.invPSpan)
	makePaint := func(r, g, b, a, tintMode float32) core.ShaderPaint {
		u := core.Uniforms{
			"RectOrigin":      []float32{bx, by},
			"LightColorScale": []float32{r, g, b, a},
			"DirProj":         []float32{float32(data.cosA), float32(data.sinA), float32(data.pMin), float32(data.invPSpan)},
			"DirDepth":        []float32{float32(data.fMin), float32(data.invFSpan), float32(data.bias), float32(data.maxDistNorm)},
			"ShadowParams":    []float32{float32(filter), stepTexels, tintMode, 0},
		}
		return prog.Paint(u, shadowTex)
	}

	emitPasses := func(comp core.CompositeOp) {
		if comp == core.CompositeLighter && eff > 1.0 {
			rem := min(eff, 4.0)
			for rem > 1e-4 {
				step := min(rem, 1.0)
				d.DrawShader(makePaint(float32(lr), float32(lg), float32(lb), float32(step), 0), bx, by, bw, bh)
				rem -= step
			}
		} else {
			d.DrawShader(makePaint(float32(lr), float32(lg), float32(lb), float32(eff), 0), bx, by, bw, bh)
		}
	}

	switch dl.Blend {
	case BlendSubtract:
		d.Save()
		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(bx, by, bw, bh)

		d.SetComposite(core.CompositeLighter)
		emitPasses(core.CompositeLighter)

		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(bx, by, bw, bh)
		d.Restore()
	case BlendMix:
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		emitPasses(core.CompositeSourceOver)
		d.Restore()
	default:
		d.Save()
		d.SetComposite(addComp)
		emitPasses(addComp)
		d.Restore()
	}

	if sr, sg, sb, sa := dl.ShadowColor.Components(); sa > 0 {
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		d.DrawShader(makePaint(float32(sr), float32(sg), float32(sb), float32(sa), 1), bx, by, bw, bh)
		d.Restore()
	}
}

func drawDirectionalLightFilteredCPU(d *core.Drawing, dl *DirectionalLight, bx, by, bw, bh float32, data *dirShadowData, filter ShadowFilter, smooth float32, addComp core.CompositeOp, version uint64) {
	lr, lg, lb, la := dl.Color.Components()
	eff := la * float64(dl.Energy)
	if eff <= 0 {
		return
	}
	rw, rh := fallbackRasterDims(bw, bh)
	scaleX := float64(bw) / float64(rw)
	scaleY := float64(bh) / float64(rh)

	sr, sg, sb, sa := dl.ShadowColor.Components()
	hasShadowColor := sa > 0

	var tintImg *image.RGBA
	if hasShadowColor {
		tintImg = image.NewRGBA(image.Rect(0, 0, rw, rh))
	}

	rasterPass := func(scale float64, buildTint bool, passVer uint64) core.ImageSource {
		litImg := image.NewRGBA(image.Rect(0, 0, rw, rh))
		for py := range rh {
			wy := float64(by) + (float64(py)+0.5)*scaleY
			rowOff := py * litImg.Stride
			for px := range rw {
				wx := float64(bx) + (float64(px)+0.5)*scaleX
				vis := sampleDirectionalShadowCPU(data, wx, wy, filter, smooth)
				off := rowOff + px*4
				if vis > 0 {
					a := clamp01(scale * vis)
					litImg.Pix[off+0] = uint8(u8(lr * a))
					litImg.Pix[off+1] = uint8(u8(lg * a))
					litImg.Pix[off+2] = uint8(u8(lb * a))
					litImg.Pix[off+3] = uint8(u8(a))
				}
				if buildTint && hasShadowColor && vis < 1.0 {
					ta := clamp01((1.0 - vis) * sa)
					tintImg.Pix[off+0] = uint8(u8(sr * ta))
					tintImg.Pix[off+1] = uint8(u8(sg * ta))
					tintImg.Pix[off+2] = uint8(u8(sb * ta))
					tintImg.Pix[off+3] = uint8(u8(ta))
				}
			}
		}
		return core.ImageSource{
			Pixels:  litImg,
			Version: passVer | 1,
			Frozen:  true,
			Size:    core.Size{Width: core.Points(rw), Height: core.Points(rh)},
		}
	}

	emitCPUPasses := func(comp core.CompositeOp) {
		if comp == core.CompositeLighter && eff > 1.0 {
			rem := min(eff, 4.0)
			fullSrc := rasterPass(1.0, true, version)
			for rem >= 1.0-1e-4 {
				d.DrawImageIn(fullSrc, bx, by, bw, bh)
				rem -= 1.0
			}
			if rem > 1e-4 {
				tailSrc := rasterPass(rem, false, version^0x3c3c3c3c)
				d.DrawImageIn(tailSrc, bx, by, bw, bh)
			}
		} else {
			src := rasterPass(eff, true, version)
			d.DrawImageIn(src, bx, by, bw, bh)
		}
	}

	switch dl.Blend {
	case BlendSubtract:
		d.Save()
		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(bx, by, bw, bh)

		d.SetComposite(core.CompositeLighter)
		emitCPUPasses(core.CompositeLighter)

		d.SetComposite(core.CompositeDifference)
		d.SetFillColor(opaqueWhite)
		d.FillRect(bx, by, bw, bh)
		d.Restore()
	case BlendMix:
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		emitCPUPasses(core.CompositeSourceOver)
		d.Restore()
	default:
		d.Save()
		d.SetComposite(addComp)
		emitCPUPasses(addComp)
		d.Restore()
	}

	if tintImg != nil {
		tintSrc := core.ImageSource{
			Pixels:  tintImg,
			Version: (version ^ 0x5a5a5a5a) | 1,
			Frozen:  true,
			Size:    core.Size{Width: core.Points(rw), Height: core.Points(rh)},
		}
		d.Save()
		d.SetComposite(core.CompositeSourceOver)
		d.DrawImageIn(tintSrc, bx, by, bw, bh)
		d.Restore()
	}
}
