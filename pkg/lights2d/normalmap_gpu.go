package lights2d

import (
	"image"
	"image/color"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// MaxGPUNormalLights is the maximum number of point/spot lights evaluated
	// per draw in the GPU normal-map Kage shader.
	MaxGPUNormalLights = 32
	// MaxGPUDirectionalLights is the maximum number of directional lights
	// evaluated per draw in the GPU normal-map Kage shader.
	MaxGPUDirectionalLights = 4
)

// normalMapKageSource is the Kage fragment shader that shades a diffuse sprite
// (image0) using a tangent-space normal map (image1) and a 1D shadow-distance
// atlas (image2) against up to MaxGPUNormalLights point/spot lights and
// MaxGPUDirectionalLights directional lights in a single GPU pass.
const normalMapKageSource = `package main

var Ambient vec4
var SpritePos vec2
var DefaultLightZ float
var LightCount float
var DirLightCount float
var HasNormalMap float
var LightPosRadiusHeight [32]vec4
var LightColorScale [32]vec4
var LightConeFalloffBlend [32]vec4
var LightShadowParams [32]vec4
var DirLightDirBlend [4]vec4
var DirLightColorScale [4]vec4
var DirShadowParams [4]vec4
var DirShadowProj [4]vec4
var DirShadowDepth [4]vec4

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

func cmpPolarBin2(idx float, w float, rowY float, fragDist float, bias float) float {
	tx := wrapIdx(idx, w) + 0.5
	occDist := decodeDist16(image2At(vec2(tx, rowY)))
	if fragDist <= occDist+bias {
		return 1.0
	}
	return 0.0
}

func samplePolarLinear2(sx float, w float, rowY float, fragDist float, bias float) float {
	shifted := sx - 0.5
	x0 := floor(shifted)
	f := shifted - x0
	v0 := cmpPolarBin2(x0, w, rowY, fragDist, bias)
	v1 := cmpPolarBin2(x0+1.0, w, rowY, fragDist, bias)
	return mix(v0, v1, f)
}

func samplePolarShadow2(dx float, dy float, radius float, row float, mode float, smoothStep float, bias float) float {
	dist := sqrt(dx*dx + dy*dy)
	if dist <= 0.0001 || radius <= 0.0 {
		return 1.0
	}
	fragDist := dist / radius
	if fragDist >= 1.0 {
		return 1.0
	}
	w := image2Size().x
	rowY := row + 0.5
	ang := atan2(dy, dx)
	u := (ang + 3.14159265) / 6.2831853
	u = u - floor(u)
	baseX := u * w

	if mode < 0.5 {
		return cmpPolarBin2(floor(baseX), w, rowY, fragDist, bias)
	}
	if mode < 1.5 {
		vis := 0.0
		vis = vis + 0.13*samplePolarLinear2(baseX-2.0*smoothStep, w, rowY, fragDist, bias)
		vis = vis + 0.22*samplePolarLinear2(baseX-1.0*smoothStep, w, rowY, fragDist, bias)
		vis = vis + 0.30*samplePolarLinear2(baseX, w, rowY, fragDist, bias)
		vis = vis + 0.22*samplePolarLinear2(baseX+1.0*smoothStep, w, rowY, fragDist, bias)
		vis = vis + 0.13*samplePolarLinear2(baseX+2.0*smoothStep, w, rowY, fragDist, bias)
		return clamp(vis, 0.0, 1.0)
	}
	vis := 0.0
	vis = vis + 0.010831*samplePolarLinear2(baseX-6.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.024437*samplePolarLinear2(baseX-5.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.047552*samplePolarLinear2(baseX-4.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.079805*samplePolarLinear2(baseX-3.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.115517*samplePolarLinear2(baseX-2.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.144215*samplePolarLinear2(baseX-1.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.155286*samplePolarLinear2(baseX, w, rowY, fragDist, bias)
	vis = vis + 0.144215*samplePolarLinear2(baseX+1.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.115517*samplePolarLinear2(baseX+2.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.079805*samplePolarLinear2(baseX+3.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.047552*samplePolarLinear2(baseX+4.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.024437*samplePolarLinear2(baseX+5.0*smoothStep, w, rowY, fragDist, bias)
	vis = vis + 0.010831*samplePolarLinear2(baseX+6.0*smoothStep, w, rowY, fragDist, bias)
	return clamp(vis, 0.0, 1.0)
}

func cmpDirBin2(idx float, w float, rowY float, fNorm float, bias float, maxDistNorm float) float {
	if idx < 0.0 || idx >= w {
		return 1.0
	}
	tx := idx + 0.5
	fStart := decodeDist16(image2At(vec2(tx, rowY)))
	if fStart >= 0.999 {
		return 1.0
	}
	if fNorm <= fStart+bias {
		return 1.0
	}
	if maxDistNorm > 0.0 {
		fEnd := decodeDist16(image2At(vec2(tx, rowY+1.0)))
		if fNorm > fEnd+maxDistNorm {
			return 1.0
		}
	}
	return 0.0
}

func sampleDirLinear2(sx float, w float, rowY float, fNorm float, bias float, maxDistNorm float) float {
	shifted := sx - 0.5
	x0 := floor(shifted)
	f := shifted - x0
	v0 := cmpDirBin2(x0, w, rowY, fNorm, bias, maxDistNorm)
	v1 := cmpDirBin2(x0+1.0, w, rowY, fNorm, bias, maxDistNorm)
	return mix(v0, v1, f)
}

func sampleDirShadow2(u float, fNorm float, row float, bias float, maxDistNorm float, mode float, smoothStep float) float {
	w := image2Size().x
	rowY := row + 0.5
	baseX := u * w
	if mode < 0.5 {
		return cmpDirBin2(floor(baseX), w, rowY, fNorm, bias, maxDistNorm)
	}
	if mode < 1.5 {
		vis := 0.0
		vis = vis + 0.13*sampleDirLinear2(baseX-2.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
		vis = vis + 0.22*sampleDirLinear2(baseX-1.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
		vis = vis + 0.30*sampleDirLinear2(baseX, w, rowY, fNorm, bias, maxDistNorm)
		vis = vis + 0.22*sampleDirLinear2(baseX+1.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
		vis = vis + 0.13*sampleDirLinear2(baseX+2.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
		return clamp(vis, 0.0, 1.0)
	}
	vis := 0.0
	vis = vis + 0.010831*sampleDirLinear2(baseX-6.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.024437*sampleDirLinear2(baseX-5.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.047552*sampleDirLinear2(baseX-4.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.079805*sampleDirLinear2(baseX-3.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.115517*sampleDirLinear2(baseX-2.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.144215*sampleDirLinear2(baseX-1.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.155286*sampleDirLinear2(baseX, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.144215*sampleDirLinear2(baseX+1.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.115517*sampleDirLinear2(baseX+2.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.079805*sampleDirLinear2(baseX+3.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.047552*sampleDirLinear2(baseX+4.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.024437*sampleDirLinear2(baseX+5.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	vis = vis + 0.010831*sampleDirLinear2(baseX+6.0*smoothStep, w, rowY, fNorm, bias, maxDistNorm)
	return clamp(vis, 0.0, 1.0)
}

func Fragment(dst vec4, pos vec2) vec4 {
	diff := image0At(dst.xy)
	if diff.a <= 0.0 {
		return vec4(0.0)
	}

	n := vec3(0.0, 0.0, 1.0)
	if HasNormalMap > 0.5 {
		ns := image1At(dst.xy)
		if ns.a > 0.001 {
			raw := ns.rgb / ns.a
			nv := raw*2.0 - vec3(1.0)
			nLen := length(nv)
			if nLen > 0.0001 {
				n = nv / nLen
			}
		}
	}

	worldPos := SpritePos + pos
	lit := Ambient.rgb * Ambient.a

	for i := 0; i < 32; i++ {
		if float(i) >= LightCount {
			break
		}
		prh := LightPosRadiusHeight[i]
		cs := LightColorScale[i]
		cfb := LightConeFalloffBlend[i]

		radius := prh.z
		if radius <= 0.0 || cs.a <= 0.0 {
			continue
		}
		dxy := prh.xy - worldPos
		distSq := dot(dxy, dxy)
		if distSq >= radius*radius {
			continue
		}
		dist := sqrt(distSq)
		t := clamp(1.0-dist/radius, 0.0, 1.0)
		atten := pow(t, cfb.z)

		spread := cfb.y
		if spread > 0.0 && spread < 6.2831853 && dist > 0.0001 {
			halfSpread := spread * 0.5
			ang := atan2(-dxy.y, -dxy.x)
			angDiff := abs(wrapAngle(ang - cfb.x))
			if angDiff >= halfSpread {
				continue
			}
			u := clamp(angDiff/halfSpread, 0.0, 1.0)
			atten = atten * (1.0 - u*u*(3.0-2.0*u))
		}

		lz := prh.w
		if lz <= 0.0 {
			lz = DefaultLightZ
		}
		lVec := vec3(dxy.x, dxy.y, lz)
		lLen := length(lVec)
		ndotl := n.z
		if lLen > 0.0001 {
			ndotl = dot(n, lVec) / lLen
		}
		if ndotl <= 0.0 {
			continue
		}

		sp := LightShadowParams[i]
		vis := 1.0
		if sp.x >= 0.0 {
			vis = samplePolarShadow2(-dxy.x, -dxy.y, radius, sp.x, sp.y, sp.z, sp.w)
			if vis <= 0.0 {
				continue
			}
		}

		contrib := cs.a * atten * ndotl * vis
		blend := cfb.w
		if blend > 1.5 {
			m := clamp(contrib, 0.0, 1.0)
			lit = mix(lit, cs.rgb, m)
		} else if blend > 0.5 {
			lit = max(vec3(0.0), lit-cs.rgb*contrib)
		} else {
			lit = lit + cs.rgb*contrib
		}
	}

	for j := 0; j < 4; j++ {
		if float(j) >= DirLightCount {
			break
		}
		db := DirLightDirBlend[j]
		cs := DirLightColorScale[j]
		if cs.a <= 0.0 {
			continue
		}
		ndotl := dot(n, db.xyz)
		if ndotl <= 0.0 {
			continue
		}

		dsp := DirShadowParams[j]
		vis := 1.0
		if dsp.x >= 0.0 {
			dp := DirShadowProj[j]
			dd := DirShadowDepth[j]
			p := -worldPos.x*dp.y + worldPos.y*dp.x
			f := worldPos.x*dp.x + worldPos.y*dp.y
			u := (p - dp.z) * dp.w
			fNorm := (f - dd.x) * dd.y
			vis = sampleDirShadow2(u, fNorm, dsp.x, dd.z, dsp.w, dsp.y, dsp.z)
			if vis <= 0.0 {
				continue
			}
		}

		contrib := cs.a * ndotl * vis
		blend := db.w
		if blend > 1.5 {
			m := clamp(contrib, 0.0, 1.0)
			lit = mix(lit, cs.rgb, m)
		} else if blend > 0.5 {
			lit = max(vec3(0.0), lit-cs.rgb*contrib)
		} else {
			lit = lit + cs.rgb*contrib
		}
	}

	lit = max(lit, vec3(0.0))
	rgb := min(diff.rgb*lit, vec3(diff.a))
	return vec4(rgb, diff.a)
}
`

var (
	normalShaderOnce sync.Once
	normalShaderProg *core.ShaderProgram
	normalShaderErr  error

	flatNormalOnce sync.Once
	flatNormalSrc  core.ImageSource
)

// NormalMapShader returns the compiled Kage ShaderProgram that shades
// normal-mapped 2D sprites against up to MaxGPUNormalLights point/spot lights
// and MaxGPUDirectionalLights directional lights on the GPU, including 1D
// shadow-distance map lookups on image2 with optional PCF5/PCF13 filtering.
//
// The program is compiled once on first use. On builds where shaders are
// unavailable (such as nsgo_noshader), NormalMapShader returns (nil, err)
// matching errors.ErrUnsupported, and callers fall back to CPU ShadeNormalMap.
func NormalMapShader() (*core.ShaderProgram, error) {
	normalShaderOnce.Do(func() {
		normalShaderProg, normalShaderErr = core.CompileShader(normalMapKageSource)
	})
	return normalShaderProg, normalShaderErr
}

func defaultFlatNormalSource() core.ImageSource {
	flatNormalOnce.Do(func() {
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.SetRGBA(0, 0, color.RGBA{R: 128, G: 128, B: 255, A: 255})
		flatNormalSrc = core.ImageSource{
			Pixels:  img,
			Version: 1,
			Frozen:  true,
			Size:    core.Size{Width: 1, Height: 1},
		}
	})
	return flatNormalSrc
}

type normalShaderUniformBufs struct {
	posRadiusHeight  [MaxGPUNormalLights * 4]float32
	colorScale       [MaxGPUNormalLights * 4]float32
	coneFalloffBlend [MaxGPUNormalLights * 4]float32
	lightShadow      [MaxGPUNormalLights * 4]float32
	dirDirBlend      [MaxGPUDirectionalLights * 4]float32
	dirColorScale    [MaxGPUDirectionalLights * 4]float32
	dirShadowParams  [MaxGPUDirectionalLights * 4]float32
	dirShadowProj    [MaxGPUDirectionalLights * 4]float32
	dirShadowDepth   [MaxGPUDirectionalLights * 4]float32
	uniforms         core.Uniforms
}

func (b *normalShaderUniformBufs) ensureMap() core.Uniforms {
	if b.uniforms == nil {
		b.uniforms = make(core.Uniforms, 15)
	}
	return b.uniforms
}

type gpuNormalSpriteCache struct {
	diffuseSrc    *image.NRGBA
	diffusePixels *image.RGBA
	diffuseVer    uint64

	normalSrc    *image.NRGBA
	normalPixels *image.RGBA
	normalVer    uint64

	shadowAtlasPixels *image.RGBA
	shadowAtlasHash   uint64
	shadowAtlasVer    uint64
	shadowAtlasRows   int

	dirty bool
}

// NormalMapPaint returns a core.ShaderPaint ready for Drawing.SetShader that
// shades a sprite covering [spriteX, spriteX+spriteW] x [spriteY, spriteY+spriteH]
// using normalMap (empty uses a flat forward normal) against active lights and
// directional lights matching itemMask, binding a 1D shadow-distance atlas on
// image2 when shadow-casting lights and occluders are active.
//
// Pass itemMask == 0 to match all lights, or a specific 32-bit layer/object
// light mask. It returns (core.ShaderPaint{}, false) when GPU shaders are
// unavailable.
func (s *Scene) NormalMapPaint(normalMap core.ImageSource, spriteX, spriteY, spriteW, spriteH, lightZ float32, itemMask uint32) (core.ShaderPaint, bool) {
	var bufs normalShaderUniformBufs
	return s.normalMapPaintInto(&bufs, nil, normalMap, spriteX, spriteY, spriteW, spriteH, lightZ, itemMask)
}

func gpuShadowFilterForLight(l *Light) (ShadowFilter, float32) {
	f := effectiveShadowFilter(l.ShadowFilter)
	if f != ShadowFilterNone {
		return f, effectiveShadowFilterSmooth(l.ShadowFilterSmooth)
	}
	if isFinite32(l.ShadowSoftness) && l.ShadowSoftness > 0 && isFinite32(l.Radius) && l.Radius > 0 {
		ang := math.Atan2(float64(l.ShadowSoftness), math.Max(float64(l.Radius)*0.35, 1.0))
		texels := float32(ang * float64(shadowMapWidth) / twoPi * 0.5)
		return ShadowFilterPCF5, effectiveShadowFilterSmooth(texels)
	}
	return ShadowFilterNone, 1.0
}

func gpuShadowFilterForDirLight(dl *DirectionalLight, invPSpan float64) (ShadowFilter, float32) {
	f := effectiveShadowFilter(dl.ShadowFilter)
	if f != ShadowFilterNone {
		return f, dirShadowStepTexels(dl.ShadowFilterSmooth, invPSpan)
	}
	if isFinite32(dl.ShadowSoftness) && dl.ShadowSoftness > 0 {
		worldStep := float32(float64(dl.ShadowSoftness) * 24.0)
		return ShadowFilterPCF5, dirShadowStepTexels(worldStep, invPSpan)
	}
	return ShadowFilterNone, 1.0
}

type pendingPolarShadow struct {
	lightIdx int
	row      int
	l        *Light
}

type pendingDirShadow struct {
	dirIdx int
	row    int
	dl     *DirectionalLight
	data   dirShadowData
}

func (s *Scene) normalMapPaintInto(bufs *normalShaderUniformBufs, cache *gpuNormalSpriteCache, normalMap core.ImageSource, spriteX, spriteY, spriteW, spriteH, lightZ float32, itemMask uint32) (core.ShaderPaint, bool) {
	prog, err := NormalMapShader()
	if err != nil || prog == nil {
		return core.ShaderPaint{}, false
	}
	if !isFinite32(spriteX) || !isFinite32(spriteY) {
		return core.ShaderPaint{}, false
	}

	if itemMask == 0 {
		itemMask = ^uint32(0)
	}
	if !isFinite32(lightZ) || lightZ <= 0 {
		lightZ = defaultLightZ
	}

	var ambient core.Color
	lightCount := 0
	dirCount := 0

	cullByBounds := isFinite32(spriteW) && isFinite32(spriteH) && spriteW > 0 && spriteH > 0
	sx0, sy0 := float64(spriteX), float64(spriteY)
	var sx1, sy1 float64
	if cullByBounds {
		sx1, sy1 = sx0+float64(spriteW), sy0+float64(spriteH)
	} else if !normalMap.Empty() && normalMap.Size.Width > 0 && normalMap.Size.Height > 0 {
		sx1, sy1 = sx0+float64(normalMap.Size.Width), sy0+float64(normalMap.Size.Height)
	} else if !normalMap.Empty() && normalMap.Pixels != nil && !normalMap.Pixels.Rect.Empty() {
		sx1, sy1 = sx0+float64(normalMap.Pixels.Rect.Dx()), sy0+float64(normalMap.Pixels.Rect.Dy())
	} else {
		sx1, sy1 = sx0+128, sy0+128
	}

	// Track which active point/directional lights require rows in the 1D shadow atlas.
	var polarJobsBuf [MaxGPUNormalLights]pendingPolarShadow
	polarJobs := polarJobsBuf[:0]
	var dirJobsBuf [MaxGPUDirectionalLights]pendingDirShadow
	dirJobs := dirJobsBuf[:0]
	shadowRowCount := 0

	var allOccs []Occluder
	if s != nil {
		ambient = s.Ambient
		allOccs = s.shadowOccluders()
		rf := s.currentRange()

		for _, l := range s.Lights {
			if lightCount >= MaxGPUNormalLights {
				break
			}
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
			if cullByBounds {
				if lx+r < sx0 || lx-r > sx1 || ly+r < sy0 || ly-r > sy1 {
					continue
				}
			}
			base := lightCount * 4
			bufs.posRadiusHeight[base+0] = l.X
			bufs.posRadiusHeight[base+1] = l.Y
			bufs.posRadiusHeight[base+2] = l.Radius
			if isFinite32(l.Height) && l.Height > 0 {
				bufs.posRadiusHeight[base+3] = l.Height
			} else {
				bufs.posRadiusHeight[base+3] = 0
			}

			bufs.colorScale[base+0] = float32(lr)
			bufs.colorScale[base+1] = float32(lg)
			bufs.colorScale[base+2] = float32(lb)
			bufs.colorScale[base+3] = float32(la * float64(l.Intensity))

			if l.isSpotlight() {
				bufs.coneFalloffBlend[base+0] = l.ConeAngle
				bufs.coneFalloffBlend[base+1] = l.ConeSpread
			} else {
				bufs.coneFalloffBlend[base+0] = 0
				bufs.coneFalloffBlend[base+1] = 0
			}
			bufs.coneFalloffBlend[base+2] = float32(l.effectiveFalloff())
			bufs.coneFalloffBlend[base+3] = float32(l.Blend)

			bufs.lightShadow[base+0] = -1
			bufs.lightShadow[base+1] = 0
			bufs.lightShadow[base+2] = 1
			bufs.lightShadow[base+3] = 0

			if l.CastShadows && len(allOccs) > 0 {
				hasMatch := false
				for _, occ := range allOccs {
					if occluderMatchesMask(occ.LightMask, l.ShadowMask) && occluderOverlapsBox(occ, lx-r, ly-r, lx+r, ly+r) {
						hasMatch = true
						break
					}
				}
				if hasMatch {
					row := shadowRowCount
					shadowRowCount++
					fMode, fSmooth := gpuShadowFilterForLight(l)
					bufs.lightShadow[base+0] = float32(row)
					bufs.lightShadow[base+1] = float32(fMode)
					bufs.lightShadow[base+2] = fSmooth
					bufs.lightShadow[base+3] = float32(polarShadowBias(r))
					polarJobs = append(polarJobs, pendingPolarShadow{lightIdx: lightCount, row: row, l: l})
				}
			}

			lightCount++
		}

		for _, dl := range s.DirectionalLights {
			if dirCount >= MaxGPUDirectionalLights {
				break
			}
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
			base := dirCount * 4
			bufs.dirDirBlend[base+0] = float32(lx)
			bufs.dirDirBlend[base+1] = float32(ly)
			bufs.dirDirBlend[base+2] = float32(lz)
			bufs.dirDirBlend[base+3] = float32(dl.Blend)

			bufs.dirColorScale[base+0] = float32(lr)
			bufs.dirColorScale[base+1] = float32(lg)
			bufs.dirColorScale[base+2] = float32(lb)
			bufs.dirColorScale[base+3] = float32(la * float64(dl.Energy))

			bufs.dirShadowParams[base+0] = -1
			bufs.dirShadowParams[base+1] = 0
			bufs.dirShadowParams[base+2] = 1
			bufs.dirShadowParams[base+3] = 0
			bufs.dirShadowProj[base+0] = 0
			bufs.dirShadowProj[base+1] = 0
			bufs.dirShadowProj[base+2] = 0
			bufs.dirShadowProj[base+3] = 0
			bufs.dirShadowDepth[base+0] = 0
			bufs.dirShadowDepth[base+1] = 0
			bufs.dirShadowDepth[base+2] = 0
			bufs.dirShadowDepth[base+3] = 0

			if dl.CastShadows && len(allOccs) > 0 {
				segs := appendOccluderSegmentsForMask(nil, allOccs, dl.ShadowMask)
				if len(segs) > 0 {
					maxDist := float64(dl.MaxDistance)
					if !isFinite64(maxDist) || maxDist < 0 {
						maxDist = 0
					}
					data := buildDirectionalShadowData(float64(dl.Angle), maxDist, sx0, sy0, sx1, sy1, segs, true)
					row := shadowRowCount
					shadowRowCount += 2
					fMode, fSmooth := gpuShadowFilterForDirLight(dl, data.invPSpan)
					bufs.dirShadowParams[base+0] = float32(row)
					bufs.dirShadowParams[base+1] = float32(fMode)
					bufs.dirShadowParams[base+2] = fSmooth
					bufs.dirShadowParams[base+3] = float32(data.maxDistNorm)

					bufs.dirShadowProj[base+0] = float32(data.cosA)
					bufs.dirShadowProj[base+1] = float32(data.sinA)
					bufs.dirShadowProj[base+2] = float32(data.pMin)
					bufs.dirShadowProj[base+3] = float32(data.invPSpan)

					bufs.dirShadowDepth[base+0] = float32(data.fMin)
					bufs.dirShadowDepth[base+1] = float32(data.invFSpan)
					bufs.dirShadowDepth[base+2] = float32(data.bias)
					bufs.dirShadowDepth[base+3] = 0

					dirJobs = append(dirJobs, pendingDirShadow{dirIdx: dirCount, row: row, dl: dl, data: data})
				}
			}

			dirCount++
		}
	}

	// Build or reuse the 1D shadow-distance atlas for image2.
	img2 := defaultWhitePixelSource()
	if shadowRowCount > 0 {
		// Compute a deterministic content hash covering active shadow lights,
		// directional projections, and matching occluders so static frames skip
		// atlas rasterization and GPU texture re-upload.
		atlasHash := hashShadowAtlasInputs(polarJobs, dirJobs, allOccs, sx0, sy0, sx1, sy1)
		if cache != nil && cache.shadowAtlasPixels != nil && cache.shadowAtlasRows == shadowRowCount && cache.shadowAtlasHash == atlasHash {
			img2 = core.ImageSource{
				Pixels:  cache.shadowAtlasPixels,
				Version: cache.shadowAtlasVer,
				Frozen:  true,
				Size:    core.Size{Width: shadowMapWidth, Height: core.Points(shadowRowCount)},
			}
		} else {
			// Allocate a fresh immutable atlas on every miss so earlier draw ops
			// recorded into the same Drawing or retained OffscreenCanvas are
			// never mutated in place.
			atlas := image.NewRGBA(image.Rect(0, 0, shadowMapWidth, shadowRowCount))

			var segScratch [64]seg64
			for _, job := range polarJobs {
				lx, ly, r := float64(job.l.X), float64(job.l.Y), float64(job.l.Radius)
				segs := appendOccluderSegmentsForMaskInBox(segScratch[:0], allOccs, job.l.ShadowMask, lx-r, ly-r, lx+r, ly+r)
				row := buildPolarShadowRow(lx, ly, r, segs)
				writeRowToRGBA(atlas, job.row, &row.dist)
			}
			for _, job := range dirJobs {
				writeRowToRGBA(atlas, job.row, &job.data.fStart)
				writeRowToRGBA(atlas, job.row+1, &job.data.fEnd)
			}

			if cache != nil {
				cache.shadowAtlasPixels = atlas
				cache.shadowAtlasRows = shadowRowCount
				cache.shadowAtlasHash = atlasHash
				cache.shadowAtlasVer++
				img2 = core.ImageSource{
					Pixels:  atlas,
					Version: cache.shadowAtlasVer,
					Frozen:  true,
					Size:    core.Size{Width: shadowMapWidth, Height: core.Points(shadowRowCount)},
				}
			} else {
				img2 = core.ImageSource{
					Pixels:  atlas,
					Version: atlasHash | 1,
					Frozen:  true,
					Size:    core.Size{Width: shadowMapWidth, Height: core.Points(shadowRowCount)},
				}
			}
		}
	}

	hasNormal := float32(0)
	img1 := defaultFlatNormalSource()
	if !normalMap.Empty() {
		hasNormal = 1
		img1 = normalMap
	}

	u := bufs.ensureMap()
	u["Ambient"] = ambient
	u["SpritePos"] = []float32{spriteX, spriteY}
	u["DefaultLightZ"] = lightZ
	u["LightCount"] = float32(lightCount)
	u["DirLightCount"] = float32(dirCount)
	u["HasNormalMap"] = hasNormal
	u["LightPosRadiusHeight"] = bufs.posRadiusHeight[:lightCount*4]
	u["LightColorScale"] = bufs.colorScale[:lightCount*4]
	u["LightConeFalloffBlend"] = bufs.coneFalloffBlend[:lightCount*4]
	u["LightShadowParams"] = bufs.lightShadow[:lightCount*4]
	u["DirLightDirBlend"] = bufs.dirDirBlend[:dirCount*4]
	u["DirLightColorScale"] = bufs.dirColorScale[:dirCount*4]
	u["DirShadowParams"] = bufs.dirShadowParams[:dirCount*4]
	u["DirShadowProj"] = bufs.dirShadowProj[:dirCount*4]
	u["DirShadowDepth"] = bufs.dirShadowDepth[:dirCount*4]

	return prog.Paint(u, img1, img2), true
}

func hashShadowAtlasInputs(polarJobs []pendingPolarShadow, dirJobs []pendingDirShadow, allOccs []Occluder, sx0, sy0, sx1, sy1 float64) uint64 {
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
		if v == 0 {
			v = 0
		}
		mix32(math.Float32bits(v))
	}

	mix32(uint32(len(polarJobs)))
	for _, p := range polarJobs {
		mix32(uint32(p.row))
		mixF32(p.l.X)
		mixF32(p.l.Y)
		mixF32(p.l.Radius)
		mix32(p.l.ShadowMask)
	}
	mix32(uint32(len(dirJobs)))
	if len(dirJobs) > 0 {
		mixF32(float32(sx0))
		mixF32(float32(sy0))
		mixF32(float32(sx1))
		mixF32(float32(sy1))
	}
	for _, d := range dirJobs {
		mix32(uint32(d.row))
		mixF32(d.dl.Angle)
		mixF32(d.dl.MaxDistance)
		mix32(d.dl.ShadowMask)
	}
	mix32(uint32(len(allOccs)))
	for _, occ := range allOccs {
		mix32(occ.LightMask)
		mix32(uint32(effectiveCullMode(occ.CullMode)))
		if occ.Open {
			mix32(1)
		} else {
			mix32(0)
		}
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
	return h | 1
}

func (ns *NormalSprite) ensureGPUTextures() (diffuseSrc, normalSrc core.ImageSource, w, h float32, ok bool) {
	if ns == nil || ns.Diffuse == nil {
		return core.ImageSource{}, core.ImageSource{}, 0, 0, false
	}
	rect := ns.Diffuse.Bounds()
	iw, ih := rect.Dx(), rect.Dy()
	if iw <= 0 || ih <= 0 {
		return core.ImageSource{}, core.ImageSource{}, 0, 0, false
	}

	c := &ns.gpuCache
	rgbaRect := image.Rect(0, 0, iw, ih)
	if c.dirty || c.diffuseSrc != ns.Diffuse || c.diffusePixels == nil || c.diffusePixels.Rect != rgbaRect {
		if c.diffusePixels == nil || c.diffusePixels.Rect != rgbaRect {
			c.diffusePixels = image.NewRGBA(rgbaRect)
		}
		nrgbaToPremultipliedRGBA(c.diffusePixels, ns.Diffuse)
		c.diffuseSrc = ns.Diffuse
		c.diffuseVer++
	}
	diffuseSrc = core.ImageSource{
		Pixels:  c.diffusePixels,
		Version: c.diffuseVer,
		Size:    core.Size{Width: core.Points(iw), Height: core.Points(ih)},
	}

	if ns.NormalMap != nil && !ns.NormalMap.Bounds().Empty() {
		nr := ns.NormalMap.Bounds()
		nw, nh := nr.Dx(), nr.Dy()
		nRect := image.Rect(0, 0, nw, nh)
		if c.dirty || c.normalSrc != ns.NormalMap || c.normalPixels == nil || c.normalPixels.Rect != nRect {
			if c.normalPixels == nil || c.normalPixels.Rect != nRect {
				c.normalPixels = image.NewRGBA(nRect)
			}
			nrgbaToPremultipliedRGBA(c.normalPixels, ns.NormalMap)
			c.normalSrc = ns.NormalMap
			c.normalVer++
		}
		normalSrc = core.ImageSource{
			Pixels:  c.normalPixels,
			Version: c.normalVer,
			Size:    core.Size{Width: core.Points(nw), Height: core.Points(nh)},
		}
	} else {
		c.normalSrc = nil
	}
	c.dirty = false
	return diffuseSrc, normalSrc, float32(iw), float32(ih), true
}

func (ns *NormalSprite) drawGPU(d *core.Drawing, scene *Scene) bool {
	diffSrc, normSrc, w, h, ok := ns.ensureGPUTextures()
	if !ok {
		return false
	}
	paint, ok := scene.normalMapPaintInto(&ns.gpuBufs, &ns.gpuCache, normSrc, ns.X, ns.Y, w, h, ns.LightZ, ns.effectiveItemMask())
	if !ok {
		return false
	}
	d.SetShader(paint)
	d.DrawImage(diffSrc, ns.X, ns.Y)
	d.ClearShader()
	return true
}
