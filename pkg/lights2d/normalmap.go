package lights2d

import (
	"image"
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultLightZ            = 32
	defaultDirectionalHeight = 0.5
)

// ShadeNormalMap computes tangent-space normal-mapped lighting for diffuse
// using normalMap, placing the sprite's top-left corner at (spriteX, spriteY).
//
// Normal vectors are decoded from normalMap RGB channels as
// (nx, ny, nz) = (2*R - 1, 2*G - 1, 2*B - 1) and normalized. Each pixel's
// diffuse RGB is modulated by ambient combined with every light's color,
// intensity, blend mode, attenuation, and max(0, N·L), where L points from the
// pixel toward (light.X, light.Y, effectiveHeight). Alpha is preserved from
// diffuse.
//
// If diffuse is nil, ShadeNormalMap returns nil. If normalMap is nil, a flat
// forward-facing normal (0, 0, 1) is used.
func ShadeNormalMap(diffuse, normalMap *image.NRGBA, spriteX, spriteY float32, ambient core.Color, lights []*Light, lightZ float32) *image.NRGBA {
	return ShadeNormalMapWithOccluders(diffuse, normalMap, spriteX, spriteY, ambient, lights, lightZ, nil)
}

// ShadeNormalMapWithOccluders behaves like ShadeNormalMap and also tests
// line-of-sight shadow occlusion against occluders for lights with CastShadows
// enabled.
func ShadeNormalMapWithOccluders(diffuse, normalMap *image.NRGBA, spriteX, spriteY float32, ambient core.Color, lights []*Light, lightZ float32, occluders []Occluder) *image.NRGBA {
	if diffuse == nil {
		return nil
	}
	out := image.NewNRGBA(diffuse.Bounds())
	shadeNormalMapInto(out, diffuse, normalMap, spriteX, spriteY, ambient, lights, nil, lightZ, occluders, ^uint32(0))
	return out
}

// ShadeNormalMap shades diffuse using normalMap with the scene's Ambient,
// Lights, DirectionalLights, and Occluders, leaving occluders out when
// DisableShadows is set.
func (s *Scene) ShadeNormalMap(diffuse, normalMap *image.NRGBA, spriteX, spriteY, lightZ float32) *image.NRGBA {
	return s.ShadeNormalMapMask(diffuse, normalMap, spriteX, spriteY, lightZ, ^uint32(0))
}

// ShadeNormalMapMask shades diffuse using normalMap against lights and
// directional lights matching itemMask. An itemMask of 0 returns an unlit copy
// of diffuse.
func (s *Scene) ShadeNormalMapMask(diffuse, normalMap *image.NRGBA, spriteX, spriteY, lightZ float32, itemMask uint32) *image.NRGBA {
	if diffuse == nil {
		return nil
	}
	out := image.NewNRGBA(diffuse.Bounds())
	if itemMask == 0 {
		copy(out.Pix, diffuse.Pix)
		return out
	}
	if s == nil {
		shadeNormalMapInto(out, diffuse, normalMap, spriteX, spriteY, 0, nil, nil, lightZ, nil, itemMask)
		return out
	}
	shadeNormalMapInto(out, diffuse, normalMap, spriteX, spriteY, s.Ambient, s.Lights, s.DirectionalLights, lightZ, s.shadowOccluders(), itemMask)
	return out
}

type activeNormalLight struct {
	lx, ly             float64
	r, invR, rSq       float64
	falloff            float64
	isSpot             bool
	coneAngle          float64
	halfSpread         float64
	invHalfSpread      float64
	lr, lg, lb         float64
	scale              float64
	lz                 float64
	blend              BlendMode
	occStart           int
	occEnd             int
	softSamples        int
	invSamples         float64
	softOrigins        [7]core.Point
	hasPolarShadow     bool
	shadowFilter       ShadowFilter
	shadowFilterSmooth float32
	polarShadow        polarShadowRow
}

type activeNormalDirLight struct {
	lr, lg, lb         float64
	scale              float64
	lx, ly, lz         float64
	blend              BlendMode
	maxDist            float64
	occStart           int
	occEnd             int
	softCount          int
	invSoftCount       float64
	softCos            [5]float64
	softSin            [5]float64
	hasDirShadow       bool
	shadowFilter       ShadowFilter
	shadowFilterSmooth float32
	dirShadow          dirShadowData
}

func shadeNormalMapInto(dst, diffuse, normalMap *image.NRGBA, spriteX, spriteY float32, ambient core.Color, lights []*Light, dirLights []*DirectionalLight, lightZ float32, occluders []Occluder, itemMask uint32) {
	shadeNormalMapWithNormals(dst, diffuse, normalMap, nil, spriteX, spriteY, ambient, lights, dirLights, lightZ, occluders, itemMask, RangeFilter{})
}

func shadeNormalMapWithNormals(dst, diffuse, normalMap *image.NRGBA, decodedNormals []float64, spriteX, spriteY float32, ambient core.Color, lights []*Light, dirLights []*DirectionalLight, lightZ float32, occluders []Occluder, itemMask uint32, rf RangeFilter) {
	rect := diffuse.Bounds()
	w, h := rect.Dx(), rect.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	if itemMask == 0 {
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			dRow := (y - rect.Min.Y) * diffuse.Stride
			oRow := (y - dst.Rect.Min.Y) * dst.Stride
			copy(dst.Pix[oRow:oRow+w*4], diffuse.Pix[dRow:dRow+w*4])
		}
		return
	}

	if !isFinite32(spriteX) || !isFinite32(spriteY) {
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			dRow := (y - rect.Min.Y) * diffuse.Stride
			oRow := (y - dst.Rect.Min.Y) * dst.Stride
			copy(dst.Pix[oRow:oRow+w*4], diffuse.Pix[dRow:dRow+w*4])
		}
		return
	}
	if !isFinite32(lightZ) || lightZ <= 0 {
		lightZ = defaultLightZ
	}

	ar, ag, ab, aa := ambient.Components()
	ambR, ambG, ambB := ar*aa, ag*aa, ab*aa

	sx0, sy0 := float64(spriteX), float64(spriteY)
	sx1, sy1 := sx0+float64(w), sy0+float64(h)

	var activeBuf [16]activeNormalLight
	active := activeBuf[:0]
	var occPoolBuf [64]seg64
	occPool := occPoolBuf[:0]

	for _, l := range lights {
		if l == nil || !l.Enabled || !isFinite32(l.X) || !isFinite32(l.Y) ||
			!isFinite32(l.Radius) || !isFinite32(l.Intensity) || l.Radius <= 0 || l.Intensity <= 0 {
			continue
		}
		if !itemMatchesMask(itemMask, l.ItemMask) || !l.MatchesRange(rf) {
			continue
		}
		lr, lg, lb, la := l.Color.Components()
		if la <= 0 {
			continue
		}
		lx, ly, r := float64(l.X), float64(l.Y), float64(l.Radius)
		if lx+r < sx0 || lx-r > sx1 || ly+r < sy0 || ly-r > sy1 {
			continue
		}
		lz := float64(lightZ)
		if isFinite32(l.Height) && l.Height > 0 {
			lz = float64(l.Height)
		}
		isSpot := l.isSpotlight()
		var halfSpread, invHalfSpread float64
		if isSpot {
			halfSpread = float64(l.ConeSpread) * 0.5
			invHalfSpread = 1.0 / halfSpread
		}
		al := activeNormalLight{
			lx:            lx,
			ly:            ly,
			r:             r,
			invR:          1.0 / r,
			rSq:           r * r,
			falloff:       l.effectiveFalloff(),
			isSpot:        isSpot,
			coneAngle:     float64(l.ConeAngle),
			halfSpread:    halfSpread,
			invHalfSpread: invHalfSpread,
			lr:            lr,
			lg:            lg,
			lb:            lb,
			scale:         la * float64(l.Intensity),
			lz:            lz,
			blend:         l.Blend,
		}
		if l.CastShadows && len(occluders) > 0 {
			if effectiveShadowFilter(l.ShadowFilter) != ShadowFilterNone {
				shadowSegs := appendOccluderSegmentsForMaskInBox(nil, occluders, l.ShadowMask, lx-r, ly-r, lx+r, ly+r)
				if len(shadowSegs) > 0 {
					al.hasPolarShadow = true
					al.shadowFilter = l.ShadowFilter
					al.shadowFilterSmooth = l.ShadowFilterSmooth
					al.polarShadow = buildPolarShadowRow(lx, ly, r, shadowSegs)
				}
			} else {
				var pad float64
				if isFinite32(l.ShadowSoftness) && l.ShadowSoftness > 0 {
					pad = float64(l.ShadowSoftness)
				}
				bMinX := math.Min(lx-pad, sx0)
				bMaxX := math.Max(lx+pad, sx1)
				bMinY := math.Min(ly-pad, sy0)
				bMaxY := math.Max(ly+pad, sy1)
				occStart := len(occPool)
				occPool = appendOccluderSegmentsForMaskInBox(occPool, occluders, l.ShadowMask, bMinX, bMinY, bMaxX, bMaxY)
				if len(occPool) > occStart {
					al.occStart = occStart
					al.occEnd = len(occPool)
					al.softSamples = softPointSampleCount(l.ShadowSoftness)
					al.invSamples = 1.0 / float64(al.softSamples)
					al.softOrigins = softPointOffsets(l.X, l.Y, l.ShadowSoftness)
				}
			}
		}
		active = append(active, al)
	}

	var activeDirBuf [4]activeNormalDirLight
	activeDirs := activeDirBuf[:0]
	for _, dl := range dirLights {
		if dl == nil || dl.Disabled || !isFinite32(dl.Energy) || dl.Energy <= 0 || !isFinite32(dl.Angle) {
			continue
		}
		if !itemMatchesMask(itemMask, dl.ItemMask) || !dl.MatchesRange(rf) {
			continue
		}
		lr, lg, lb, la := dl.Color.Components()
		if la <= 0 {
			continue
		}
		sinA, cosA := math.Sincos(float64(dl.Angle))
		hz := float64(dl.Height)
		if !isFinite64(hz) || hz <= 0 {
			hz = defaultDirectionalHeight
		}
		lx, ly, lz := -cosA, -sinA, hz
		lLen := math.Sqrt(lx*lx + ly*ly + lz*lz)
		if lLen > 1e-6 {
			inv := 1.0 / lLen
			lx *= inv
			ly *= inv
			lz *= inv
		}
		maxDist := float64(dl.MaxDistance)
		if !isFinite64(maxDist) {
			maxDist = 0
		}
		ad := activeNormalDirLight{
			lr:      lr,
			lg:      lg,
			lb:      lb,
			scale:   la * float64(dl.Energy),
			lx:      lx,
			ly:      ly,
			lz:      lz,
			blend:   dl.Blend,
			maxDist: maxDist,
		}
		if dl.CastShadows && len(occluders) > 0 {
			if effectiveShadowFilter(dl.ShadowFilter) != ShadowFilterNone {
				dirSegs := appendOccluderSegmentsForMask(nil, occluders, dl.ShadowMask)
				if len(dirSegs) > 0 {
					ad.hasDirShadow = true
					ad.shadowFilter = dl.ShadowFilter
					ad.shadowFilterSmooth = dl.ShadowFilterSmooth
					ad.dirShadow = buildDirectionalShadowData(float64(dl.Angle), maxDist, sx0, sy0, sx1, sy1, dirSegs, true)
				}
			} else {
				angles, count := softDirectionalAngles(dl.Angle, dl.ShadowSoftness)
				ad.softCount = count
				ad.invSoftCount = 1.0 / float64(count)
				for i := range count {
					s, c := math.Sincos(angles[i])
					ad.softSin[i] = s
					ad.softCos[i] = c
				}
				occStart := len(occPool)
				if count == 1 {
					// Exact corridor cull along reverse ray (rx, ry) = (-cosA, -sinA).
					rx, ry := -ad.softCos[0], -ad.softSin[0]
					occPool = appendOccluderSegmentsForDirCorridor(occPool, occluders, dl.ShadowMask, sx0, sy0, sx1, sy1, rx, ry, maxDist)
				} else {
					occPool = appendOccluderSegmentsForMask(occPool, occluders, dl.ShadowMask)
				}
				if len(occPool) > occStart {
					ad.occStart = occStart
					ad.occEnd = len(occPool)
				}
			}
		}
		activeDirs = append(activeDirs, ad)
	}

	var nmRect image.Rectangle
	var nmPix []uint8
	var nmStride int
	useDecoded := len(decodedNormals) == w*h*3
	if !useDecoded && normalMap != nil {
		nmRect = normalMap.Bounds()
		nmPix = normalMap.Pix
		nmStride = normalMap.Stride
	}

	diffPix := diffuse.Pix
	dstPix := dst.Pix
	diffMinX, diffMinY := rect.Min.X, rect.Min.Y
	dstMinX, dstMinY := dst.Rect.Min.X, dst.Rect.Min.Y

	for y := diffMinY; y < rect.Max.Y; y++ {
		relY := y - diffMinY
		py := spriteY + float32(relY) + 0.5
		py64 := float64(py)
		dRow := relY * diffuse.Stride
		oRow := (y - dstMinY) * dst.Stride
		decRow := relY * w * 3
		nmYValid := !useDecoded && normalMap != nil && y >= nmRect.Min.Y && y < nmRect.Max.Y
		var nmRow int
		if nmYValid {
			nmRow = (y - nmRect.Min.Y) * nmStride
		}

		for x := diffMinX; x < rect.Max.X; x++ {
			relX := x - diffMinX
			di := dRow + relX*4
			oi := oRow + (x-dstMinX)*4

			da := diffPix[di+3]
			if da == 0 {
				dstPix[oi+0] = 0
				dstPix[oi+1] = 0
				dstPix[oi+2] = 0
				dstPix[oi+3] = 0
				continue
			}

			// Decode tangent-space normal (2*C - 1), defaulting to (0, 0, 1).
			nx, ny, nz := 0.0, 0.0, 1.0
			if useDecoded {
				k := decRow + relX*3
				nx = decodedNormals[k+0]
				ny = decodedNormals[k+1]
				nz = decodedNormals[k+2]
			} else if nmYValid && x >= nmRect.Min.X && x < nmRect.Max.X {
				ni := nmRow + (x-nmRect.Min.X)*4
				nx = float64(nmPix[ni+0])*(2.0/255.0) - 1.0
				ny = float64(nmPix[ni+1])*(2.0/255.0) - 1.0
				nz = float64(nmPix[ni+2])*(2.0/255.0) - 1.0
				nLen := math.Sqrt(nx*nx + ny*ny + nz*nz)
				if nLen > 1e-6 {
					inv := 1.0 / nLen
					nx *= inv
					ny *= inv
					nz *= inv
				} else {
					nx, ny, nz = 0, 0, 1
				}
			}

			px := spriteX + float32(relX) + 0.5
			px64 := float64(px)

			tr, tg, tb := ambR, ambG, ambB
			for i := range active {
				al := &active[i]
				dx := float64(px - float32(al.lx))
				dy := float64(py - float32(al.ly))
				distSq := dx*dx + dy*dy
				if distSq >= al.rSq {
					continue
				}
				dist := math.Sqrt(distSq)
				u := 1.0 - dist*al.invR
				var atten64 float64
				switch al.falloff {
				case 2.0:
					atten64 = u * u
				case 1.0:
					atten64 = u
				default:
					atten64 = math.Pow(u, al.falloff)
				}
				if al.isSpot && dist > 1e-6 {
					angle := math.Atan2(dy, dx)
					diff := math.Abs(wrapAngle64(angle - al.coneAngle))
					if diff >= al.halfSpread {
						continue
					}
					atten64 *= smoothstepCone(diff * al.invHalfSpread)
				}
				atten := float64(float32(atten64))
				if atten <= 0 {
					continue
				}

				lx := al.lx - px64
				ly := al.ly - py64
				dot := nx*lx + ny*ly + nz*al.lz
				if dot <= 0 {
					continue
				}
				lLen := math.Sqrt(lx*lx + ly*ly + al.lz*al.lz)
				var ndotl float64
				if lLen > 1e-6 {
					ndotl = dot / lLen
				} else {
					ndotl = nz
				}
				if ndotl <= 0 {
					continue
				}

				vis := 1.0
				if al.hasPolarShadow {
					vis = samplePolarShadowCPU(&al.polarShadow, px64-al.lx, py64-al.ly, al.shadowFilter, al.shadowFilterSmooth)
					if vis <= 0 {
						continue
					}
				} else if al.occEnd > al.occStart {
					segs := occPool[al.occStart:al.occEnd]
					hits := 0
					for s := range al.softSamples {
						if visibleSegments(float64(al.softOrigins[s].X), float64(al.softOrigins[s].Y), px64, py64, segs) {
							hits++
						}
					}
					if hits == 0 {
						continue
					}
					vis = float64(hits) * al.invSamples
				}

				contrib := al.scale * atten * ndotl * vis
				switch al.blend {
				case BlendSubtract:
					tr = max(0, tr-al.lr*contrib)
					tg = max(0, tg-al.lg*contrib)
					tb = max(0, tb-al.lb*contrib)
				case BlendMix:
					m := clamp01(contrib)
					tr = tr*(1-m) + al.lr*m
					tg = tg*(1-m) + al.lg*m
					tb = tb*(1-m) + al.lb*m
				default:
					tr += al.lr * contrib
					tg += al.lg * contrib
					tb += al.lb * contrib
				}
			}

			for i := range activeDirs {
				ad := &activeDirs[i]
				ndotl := nx*ad.lx + ny*ad.ly + nz*ad.lz
				if ndotl <= 0 {
					continue
				}
				vis := 1.0
				if ad.hasDirShadow {
					vis = sampleDirectionalShadowCPU(&ad.dirShadow, px64, py64, ad.shadowFilter, ad.shadowFilterSmooth)
					if vis <= 0 {
						continue
					}
				} else if ad.occEnd > ad.occStart {
					segs := occPool[ad.occStart:ad.occEnd]
					hits := 0
					for s := range ad.softCount {
						if directionalVisible(px64, py64, ad.softCos[s], ad.softSin[s], ad.maxDist, segs) {
							hits++
						}
					}
					if hits == 0 {
						continue
					}
					vis = float64(hits) * ad.invSoftCount
				}
				contrib := ad.scale * ndotl * vis
				switch ad.blend {
				case BlendSubtract:
					tr = max(0, tr-ad.lr*contrib)
					tg = max(0, tg-ad.lg*contrib)
					tb = max(0, tb-ad.lb*contrib)
				case BlendMix:
					m := clamp01(contrib)
					tr = tr*(1-m) + ad.lr*m
					tg = tg*(1-m) + ad.lg*m
					tb = tb*(1-m) + ad.lb*m
				default:
					tr += ad.lr * contrib
					tg += ad.lg * contrib
					tb += ad.lb * contrib
				}
			}

			dstPix[oi+0] = clampByte(float64(diffPix[di+0]) * tr)
			dstPix[oi+1] = clampByte(float64(diffPix[di+1]) * tg)
			dstPix[oi+2] = clampByte(float64(diffPix[di+2]) * tb)
			dstPix[oi+3] = da
		}
	}
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func nrgbaToPremultipliedRGBA(dst *image.RGBA, src *image.NRGBA) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	for y := range h {
		sRow := y * src.Stride
		dRow := y * dst.Stride
		for x := range w {
			si := sRow + x*4
			di := dRow + x*4
			a := src.Pix[si+3]
			switch a {
			case 0:
				dst.Pix[di+0] = 0
				dst.Pix[di+1] = 0
				dst.Pix[di+2] = 0
				dst.Pix[di+3] = 0
			case 255:
				dst.Pix[di+0] = src.Pix[si+0]
				dst.Pix[di+1] = src.Pix[si+1]
				dst.Pix[di+2] = src.Pix[si+2]
				dst.Pix[di+3] = 255
			default:
				a16 := uint16(a)
				dst.Pix[di+0] = uint8((uint16(src.Pix[si+0])*a16 + 127) / 255)
				dst.Pix[di+1] = uint8((uint16(src.Pix[si+1])*a16 + 127) / 255)
				dst.Pix[di+2] = uint8((uint16(src.Pix[si+2])*a16 + 127) / 255)
				dst.Pix[di+3] = a
			}
		}
	}
}

type normalSpriteKey struct {
	diffuse       *image.NRGBA
	normalMap     *image.NRGBA
	x, y, lightZ  float32
	lightMask     uint32
	ambient       core.Color
	lightCount    int
	dirLightCount int
	occluderCount int
	hash          uint64
}

// NormalSprite shades a diffuse/normal-map sprite pair against a lighting Scene.
//
// Draw uses the GPU Kage normal-map shader (NormalMapShader) against up to
// MaxGPUNormalLights point/spot lights and MaxGPUDirectionalLights directional
// lights when shaders are available and PreferCPU is false, uploading Diffuse
// and NormalMap pixels only when they change. Where shaders are unavailable or
// PreferCPU is true (or when calling ImageSource directly), it falls back to
// cached CPU ShadeNormalMap shading.
type NormalSprite struct {
	// Diffuse is the unlit straight-alpha sprite image.
	Diffuse *image.NRGBA
	// NormalMap is the tangent-space normal map matching Diffuse.
	NormalMap *image.NRGBA
	// X and Y are the sprite's top-left position in world coordinates.
	X, Y float32
	// LightZ is the default elevation of 2D lights above the sprite plane when a
	// light's Height is <= 0. NewNormalSprite initializes it to 32.
	LightZ float32
	// LightMask is a 32-bit bitmask matched against Light.ItemMask and
	// DirectionalLight.ItemMask. Zero matches every light.
	LightMask uint32
	// PreferCPU forces Draw to use the cached CPU ShadeNormalMap path even when
	// GPU Kage shaders are available.
	PreferCPU bool

	shaded   *image.NRGBA
	pixels   *image.RGBA
	version  uint64
	lastKey  normalSpriteKey
	valid    bool
	gpuCache gpuNormalSpriteCache
	gpuBufs  normalShaderUniformBufs

	decodedNormalSrc  *image.NRGBA
	decodedNormalRect image.Rectangle
	decodedDiffRect   image.Rectangle
	decodedNormals    []float64
	decodedNormalsOk  bool
}

// NewNormalSprite returns a NormalSprite with a default LightZ of 32.
func NewNormalSprite(diffuse, normalMap *image.NRGBA) *NormalSprite {
	return &NormalSprite{
		Diffuse:   diffuse,
		NormalMap: normalMap,
		LightZ:    defaultLightZ,
	}
}

func (ns *NormalSprite) effectiveItemMask() uint32 {
	if ns == nil || ns.LightMask == 0 {
		return ^uint32(0)
	}
	return ns.LightMask
}

// Invalidate marks both the cached CPU shaded image and uploaded GPU source
// textures stale so the next ImageSource or Draw call recomputes/re-uploads
// them. Call this after mutating Diffuse or NormalMap pixels in place.
func (ns *NormalSprite) Invalidate() {
	if ns != nil {
		ns.valid = false
		ns.gpuCache.dirty = true
		ns.decodedNormalsOk = false
	}
}

func (ns *NormalSprite) ensureDecodedNormals(rect image.Rectangle) []float64 {
	if ns.NormalMap == nil {
		return nil
	}
	nmRect := ns.NormalMap.Bounds()
	w, h := rect.Dx(), rect.Dy()
	need := w * h * 3
	if ns.decodedNormalsOk && ns.decodedNormalSrc == ns.NormalMap && ns.decodedNormalRect == nmRect && ns.decodedDiffRect == rect && len(ns.decodedNormals) == need {
		return ns.decodedNormals
	}
	if cap(ns.decodedNormals) < need {
		ns.decodedNormals = make([]float64, need)
	} else {
		ns.decodedNormals = ns.decodedNormals[:need]
	}
	nmPix := ns.NormalMap.Pix
	nmStride := ns.NormalMap.Stride
	out := ns.decodedNormals
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		relY := y - rect.Min.Y
		rowOff := relY * w * 3
		nmYValid := y >= nmRect.Min.Y && y < nmRect.Max.Y
		nmRow := (y - nmRect.Min.Y) * nmStride
		for x := rect.Min.X; x < rect.Max.X; x++ {
			k := rowOff + (x-rect.Min.X)*3
			nx, ny, nz := 0.0, 0.0, 1.0
			if nmYValid && x >= nmRect.Min.X && x < nmRect.Max.X {
				ni := nmRow + (x-nmRect.Min.X)*4
				nx = float64(nmPix[ni+0])*(2.0/255.0) - 1.0
				ny = float64(nmPix[ni+1])*(2.0/255.0) - 1.0
				nz = float64(nmPix[ni+2])*(2.0/255.0) - 1.0
				nLen := math.Sqrt(nx*nx + ny*ny + nz*nz)
				if nLen > 1e-6 {
					inv := 1.0 / nLen
					nx *= inv
					ny *= inv
					nz *= inv
				} else {
					nx, ny, nz = 0, 0, 1
				}
			}
			out[k+0] = nx
			out[k+1] = ny
			out[k+2] = nz
		}
	}
	ns.decodedNormalSrc = ns.NormalMap
	ns.decodedNormalRect = nmRect
	ns.decodedDiffRect = rect
	ns.decodedNormalsOk = true
	return ns.decodedNormals
}

// Shaded returns the most recently computed straight-alpha CPU shaded image, or
// nil if ImageSource has not been called yet.
func (ns *NormalSprite) Shaded() *image.NRGBA {
	if ns == nil {
		return nil
	}
	return ns.shaded
}

// ImageSource returns a core.ImageSource backed by premultiplied Pixels shaded
// on the CPU by scene. Repeated calls with unchanged inputs return the cached
// ImageSource with the same Version and perform no re-shading.
func (ns *NormalSprite) ImageSource(scene *Scene) core.ImageSource {
	if ns == nil || ns.Diffuse == nil {
		return core.ImageSource{}
	}
	rect := ns.Diffuse.Bounds()
	w, h := rect.Dx(), rect.Dy()
	if w <= 0 || h <= 0 {
		return core.ImageSource{}
	}

	key := ns.cacheKey(scene)
	if !ns.valid || ns.lastKey != key {
		if ns.shaded == nil || ns.shaded.Rect != rect {
			ns.shaded = image.NewNRGBA(rect)
		}
		rgbaRect := image.Rect(0, 0, w, h)
		// Allocate a fresh immutable RGBA buffer on cache miss so earlier
		// DrawImage ops recorded into the same Drawing are never mutated.
		pixels := image.NewRGBA(rgbaRect)
		var ambient core.Color
		var lights []*Light
		var dirLights []*DirectionalLight
		var occluders []Occluder
		var rf RangeFilter
		if scene != nil {
			ambient = scene.Ambient
			lights = scene.Lights
			dirLights = scene.DirectionalLights
			occluders = scene.shadowOccluders()
			rf = scene.currentRange()
		}
		shadeNormalMapWithNormals(ns.shaded, ns.Diffuse, ns.NormalMap, ns.ensureDecodedNormals(rect), ns.X, ns.Y, ambient, lights, dirLights, ns.LightZ, occluders, ns.effectiveItemMask(), rf)
		nrgbaToPremultipliedRGBA(pixels, ns.shaded)
		ns.pixels = pixels
		ns.version++
		ns.lastKey = key
		ns.valid = true
	}

	return core.ImageSource{
		Pixels:  ns.pixels,
		Version: ns.version,
		Frozen:  true,
		Size:    core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

// Draw shades and draws the sprite into d at (ns.X, ns.Y). When GPU shaders are
// available and PreferCPU is false, Draw runs the Kage normal-map shader on the
// GPU via Drawing.SetShader (including 1D shadow-map shadows with optional
// PCF5/PCF13 filtering for up to MaxGPUNormalLights point/spot lights and
// MaxGPUDirectionalLights directional lights); otherwise it falls back to the
// cached CPU ImageSource path.
func (ns *NormalSprite) Draw(d *core.Drawing, scene *Scene) {
	if ns == nil || d == nil {
		return
	}
	if !ns.PreferCPU && ns.drawGPU(d, scene) {
		return
	}
	src := ns.ImageSource(scene)
	if src.Empty() {
		return
	}
	d.DrawImage(src, ns.X, ns.Y)
}

func (ns *NormalSprite) cacheKey(scene *Scene) normalSpriteKey {
	const (
		fnvOffset = 14695981039346656037
		fnvPrime  = 1099511628211
	)
	h := uint64(fnvOffset)
	mix32 := func(v uint32) {
		h ^= uint64(v)
		h *= fnvPrime
	}
	mixF32 := func(v float32) {
		// Normalize -0 to +0 so keys match identically.
		if v == 0 {
			v = 0
		}
		mix32(math.Float32bits(v))
	}
	mixBool := func(b bool) {
		if b {
			mix32(1)
		} else {
			mix32(0)
		}
	}

	r := ns.Diffuse.Bounds()
	mix32(uint32(r.Min.X))
	mix32(uint32(r.Min.Y))
	mix32(uint32(r.Max.X))
	mix32(uint32(r.Max.Y))
	if ns.NormalMap != nil {
		nr := ns.NormalMap.Bounds()
		mix32(uint32(nr.Min.X))
		mix32(uint32(nr.Min.Y))
		mix32(uint32(nr.Max.X))
		mix32(uint32(nr.Max.Y))
	}

	key := normalSpriteKey{
		diffuse:   ns.Diffuse,
		normalMap: ns.NormalMap,
		x:         ns.X,
		y:         ns.Y,
		lightZ:    ns.LightZ,
		lightMask: ns.LightMask,
	}
	if scene != nil {
		itemMask := ns.effectiveItemMask()
		rf := scene.currentRange()
		sx0, sy0 := float64(ns.X), float64(ns.Y)
		sx1, sy1 := sx0+float64(r.Dx()), sy0+float64(r.Dy())
		finiteSprite := isFinite32(ns.X) && isFinite32(ns.Y)

		key.ambient = scene.Ambient
		mix32(uint32(scene.Ambient))

		var anyLightShadow, anyDirShadow bool
		var allShadowMasksZero bool
		var shadowMaskUnion uint32
		sMinX, sMinY := sx0, sy0
		sMaxX, sMaxY := sx1, sy1

		if finiteSprite {
			for _, l := range scene.Lights {
				if l == nil || !l.Enabled || !isFinite32(l.X) || !isFinite32(l.Y) ||
					!isFinite32(l.Radius) || !isFinite32(l.Intensity) || l.Radius <= 0 || l.Intensity <= 0 {
					continue
				}
				if !itemMatchesMask(itemMask, l.ItemMask) || !l.MatchesRange(rf) {
					continue
				}
				if uint32(l.Color)&0xff == 0 {
					continue
				}
				lx, ly, rad := float64(l.X), float64(l.Y), float64(l.Radius)
				if lx+rad < sx0 || lx-rad > sx1 || ly+rad < sy0 || ly-rad > sy1 {
					continue
				}
				key.lightCount++
				mixF32(l.X)
				mixF32(l.Y)
				mixF32(l.Radius)
				mix32(uint32(l.Color))
				mixF32(l.Intensity)
				mixF32(l.Falloff)
				mixF32(l.ConeAngle)
				mixF32(l.ConeSpread)
				mixBool(l.CastShadows)
				mix32(uint32(l.Blend))
				mixF32(l.ShadowSoftness)
				mix32(uint32(l.ShadowFilter))
				mixF32(l.ShadowFilterSmooth)
				mixF32(l.Height)
				mix32(l.ShadowMask)
				if l.CastShadows {
					anyLightShadow = true
					if l.ShadowMask == 0 {
						allShadowMasksZero = true
					} else {
						shadowMaskUnion |= l.ShadowMask
					}
					var pad float64
					if effectiveShadowFilter(l.ShadowFilter) != ShadowFilterNone {
						pad = rad
					} else if isFinite32(l.ShadowSoftness) && l.ShadowSoftness > 0 {
						pad = float64(l.ShadowSoftness)
					}
					if lx-pad < sMinX {
						sMinX = lx - pad
					}
					if lx+pad > sMaxX {
						sMaxX = lx + pad
					}
					if ly-pad < sMinY {
						sMinY = ly - pad
					}
					if ly+pad > sMaxY {
						sMaxY = ly + pad
					}
				}
			}
			for _, dl := range scene.DirectionalLights {
				if dl == nil || dl.Disabled || !isFinite32(dl.Energy) || dl.Energy <= 0 || !isFinite32(dl.Angle) {
					continue
				}
				if !itemMatchesMask(itemMask, dl.ItemMask) || !dl.MatchesRange(rf) {
					continue
				}
				if uint32(dl.Color)&0xff == 0 {
					continue
				}
				key.dirLightCount++
				mixF32(dl.Angle)
				mix32(uint32(dl.Color))
				mixF32(dl.Energy)
				mixF32(dl.MaxDistance)
				mix32(uint32(dl.Blend))
				mixBool(dl.CastShadows)
				mixF32(dl.ShadowSoftness)
				mix32(uint32(dl.ShadowFilter))
				mixF32(dl.ShadowFilterSmooth)
				mixF32(dl.Height)
				mix32(dl.ShadowMask)
				if dl.CastShadows {
					anyDirShadow = true
					if dl.ShadowMask == 0 {
						allShadowMasksZero = true
					} else {
						shadowMaskUnion |= dl.ShadowMask
					}
				}
			}
			if anyLightShadow || anyDirShadow {
				for _, occ := range scene.shadowOccluders() {
					if !allShadowMasksZero && !occluderMatchesMask(occ.LightMask, shadowMaskUnion) {
						continue
					}
					if !anyDirShadow {
						if !occluderOverlapsBox(occ, sMinX, sMinY, sMaxX, sMaxY) {
							continue
						}
					}
					key.occluderCount++
					mix32(occ.LightMask)
					mix32(uint32(effectiveCullMode(occ.CullMode)))
					mixBool(occ.Open)
					mix32(uint32(len(occ.Vertices)))
					for _, pt := range occ.Vertices {
						mixF32(float32(pt.X))
						mixF32(float32(pt.Y))
					}
					mix32(uint32(len(occ.Segments)))
					for _, seg := range occ.Segments {
						mixF32(float32(seg.A.X))
						mixF32(float32(seg.A.Y))
						mixF32(float32(seg.B.X))
						mixF32(float32(seg.B.Y))
					}
				}
			}
		}
	}
	key.hash = h
	return key
}
