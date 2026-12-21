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

// normalMapKageSource is the Kage fragment shader that shades a diffuse sprite (image0) using a tangent-space normal map (image1, with an optional specular map packed below it from row SpecularRow), a 1D shadow-distance atlas whose row ShadowTintRow holds premultiplied ShadowColor tints (image2), and an optional light cookie (image3) against up to MaxGPUNormalLights point/spot lights and MaxGPUDirectionalLights directional lights in a single GPU pass. It mirrors shadeNormalMapWithNormals.
const normalMapKageSource = `package main

var Ambient vec4
var SpritePos vec2
var DefaultLightZ float
var LightCount float
var DirLightCount float
var HasNormalMap float
var HasSpecularMap float
var SpecularRow float
var Shininess float
var ShadowTintRow float
var LightPosRadiusHeight [32]vec4
var LightColorScale [32]vec4
var LightConeFalloffBlend [32]vec4
var LightShadowParams [32]vec4
var LightCookie [32]vec4
var DirLightDirBlend [4]vec4
var DirLightColorScale [4]vec4
var DirShadowParams [4]vec4
var DirShadowProj [4]vec4
var DirShadowDepth [4]vec4

func wrapAngle(a float) float {
	return a - 6.2831853*floor((a+3.14159265)/6.2831853)
}

// cookieAt bilinearly samples the cookie at texel position p, transparent outside it.
func cookieAt(p vec2) vec4 {
	q := p - vec2(0.5)
	i := floor(q)
	f := q - i
	c00 := image3At(i + vec2(0.5, 0.5))
	c10 := image3At(i + vec2(1.5, 0.5))
	c01 := image3At(i + vec2(0.5, 1.5))
	c11 := image3At(i + vec2(1.5, 1.5))
	return mix(mix(c00, c10, f.x), mix(c01, c11, f.x), f.y)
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
	if HasNormalMap > 0.5 && (HasSpecularMap < 0.5 || dst.y < SpecularRow) {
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

	spec := vec3(0.0)
	if HasSpecularMap > 0.5 {
		spec = image1At(dst.xy + vec2(0.0, SpecularRow)).rgb
	}
	hasSpec := spec.r > 0.0 || spec.g > 0.0 || spec.b > 0.0

	worldPos := SpritePos + pos
	lit := Ambient.rgb * Ambient.a
	specLit := vec3(0.0)

	for i := 0; i < 32; i++ {
		if float(i) >= LightCount {
			break
		}
		prh := LightPosRadiusHeight[i]
		cs := LightColorScale[i]
		cfb := LightConeFalloffBlend[i]
		sp := LightShadowParams[i]
		ck := LightCookie[i]

		if cs.a <= 0.0 {
			continue
		}
		// radius shapes the falloff and cone (and the shadow tint); a cookie reaches as far as its rotated, offset rectangle, as effectiveReach computes.
		radius := prh.z
		hasCookie := ck.x > 0.0
		reach := radius
		if hasCookie {
			reach = max(radius, length(vec2(abs(ck.z)+0.5/ck.x, abs(ck.w)+0.5/ck.y)))
		}
		if reach <= 0.0 {
			continue
		}
		dxy := prh.xy - worldPos
		distSq := dot(dxy, dxy)
		if distSq >= reach*reach {
			continue
		}
		dist := sqrt(distSq)

		shape := 0.0
		if distSq < radius*radius {
			t := clamp(1.0-dist/radius, 0.0, 1.0)
			shape = pow(t, cfb.z)
			spread := cfb.y
			if spread > 0.0 && spread < 6.2831853 && dist > 0.0001 {
				halfSpread := spread * 0.5
				ang := atan2(-dxy.y, -dxy.x)
				angDiff := abs(wrapAngle(ang - cfb.x))
				if angDiff >= halfSpread {
					shape = 0.0
				} else {
					u := clamp(angDiff/halfSpread, 0.0, 1.0)
					shape = shape * (1.0 - u*u*(3.0-2.0*u))
				}
			}
		}

		// w is the per-channel light weight: the premultiplied cookie sample, or shape for an untextured light.
		w := vec4(shape)
		if hasCookie {
			d := -dxy
			c := cos(cfb.x)
			s := sin(cfb.x)
			uv := vec2((c*d.x+s*d.y-ck.z)*ck.x+0.5, (c*d.y-s*d.x-ck.w)*ck.y+0.5)
			w = cookieAt(uv * image3Size())
		}
		tint := vec4(0.0)
		if sp.x >= 0.0 && shape > 0.0 {
			tint = image2At(vec2(float(i)+0.5, ShadowTintRow+0.5))
		}
		tinted := tint.a > 0.0
		lighted := w.a > 0.0 || w.r > 0.0 || w.g > 0.0 || w.b > 0.0
		if !lighted && !tinted {
			continue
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
			lighted = false
		}
		if !lighted && !tinted {
			continue
		}

		vis := 1.0
		if sp.x >= 0.0 {
			vis = samplePolarShadow2(-dxy.x, -dxy.y, reach, sp.x, sp.y, sp.z, sp.w)
		}

		if lighted && vis > 0.0 {
			contrib := cs.a * ndotl * vis
			blend := cfb.w
			if blend > 1.5 {
				if hasCookie {
					e := clamp(contrib, 0.0, 1.0)
					lit = lit*(1.0-w.a*e) + cs.rgb*w.rgb*e
				} else {
					m := clamp(contrib*w.a, 0.0, 1.0)
					lit = mix(lit, cs.rgb, m)
				}
			} else if blend > 0.5 {
				lit = max(vec3(0.0), lit-cs.rgb*w.rgb*contrib)
			} else {
				lit = lit + cs.rgb*w.rgb*contrib
				if hasSpec && lLen > 0.0001 {
					h := lVec/lLen + vec3(0.0, 0.0, 1.0)
					hLen := length(h)
					if hLen > 0.0001 {
						ndoth := dot(n, h) / hLen
						if ndoth > 0.0 {
							specLit = specLit + cs.rgb*w.rgb*(cs.a*pow(ndoth, Shininess)*vis)
						}
					}
				}
			}
		}
		if tinted && vis < 1.0 {
			f := (1.0 - vis) * shape
			lit = lit*(1.0-f*tint.a) + tint.rgb*f
		}
	}

	for j := 0; j < 4; j++ {
		if float(j) >= DirLightCount {
			break
		}
		db := DirLightDirBlend[j]
		cs := DirLightColorScale[j]
		dsp := DirShadowParams[j]
		if cs.a <= 0.0 {
			continue
		}
		ndotl := dot(n, db.xyz)
		tint := vec4(0.0)
		if dsp.x >= 0.0 {
			tint = image2At(vec2(float(j)+32.5, ShadowTintRow+0.5))
		}
		tinted := tint.a > 0.0
		lighted := ndotl > 0.0
		if !lighted && !tinted {
			continue
		}

		vis := 1.0
		if dsp.x >= 0.0 {
			dp := DirShadowProj[j]
			dd := DirShadowDepth[j]
			p := -worldPos.x*dp.y + worldPos.y*dp.x
			f := worldPos.x*dp.x + worldPos.y*dp.y
			u := (p - dp.z) * dp.w
			fNorm := (f - dd.x) * dd.y
			vis = sampleDirShadow2(u, fNorm, dsp.x, dd.z, dsp.w, dsp.y, dsp.z)
		}

		if lighted && vis > 0.0 {
			contrib := cs.a * ndotl * vis
			blend := db.w
			if blend > 1.5 {
				m := clamp(contrib, 0.0, 1.0)
				lit = mix(lit, cs.rgb, m)
			} else if blend > 0.5 {
				lit = max(vec3(0.0), lit-cs.rgb*contrib)
			} else {
				lit = lit + cs.rgb*contrib
				if hasSpec {
					h := db.xyz + vec3(0.0, 0.0, 1.0)
					hLen := length(h)
					if hLen > 0.0001 {
						ndoth := dot(n, h) / hLen
						if ndoth > 0.0 {
							specLit = specLit + cs.rgb*(cs.a*pow(ndoth, Shininess)*vis)
						}
					}
				}
			}
		}
		if tinted && vis < 1.0 {
			f := 1.0 - vis
			lit = lit*(1.0-f*tint.a) + tint.rgb*f
		}
	}

	lit = max(lit, vec3(0.0))
	rgb := min(diff.rgb*lit+spec*specLit*diff.a, vec3(diff.a))
	return vec4(rgb, diff.a)
}
`

var (
	normalShaderOnce sync.Once
	normalShaderProg *core.ShaderProgram
	normalShaderErr  error

	flatNormalOnce sync.Once
	flatNormalSrc  core.ImageSource

	clearImageOnce sync.Once
	clearImageSrc  core.ImageSource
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

// clearImageSource is the transparent 1x1 image bound to the shader's cookie slot when no textured light reaches the sprite.
func clearImageSource() core.ImageSource {
	clearImageOnce.Do(func() {
		clearImageSrc = core.ImageSource{
			Pixels:  image.NewRGBA(image.Rect(0, 0, 1, 1)),
			Version: 1,
			Frozen:  true,
			Size:    core.Size{Width: 1, Height: 1},
		}
	})
	return clearImageSrc
}

// sameImageSource reports whether a and b name the same image, comparing identities rather than hashing Data.
func sameImageSource(a, b core.ImageSource) bool {
	if a.Version != b.Version || a.Size != b.Size || a.URI != b.URI || a.Pixels != b.Pixels ||
		a.Offscreen != b.Offscreen || a.Compressed != b.Compressed || len(a.Data) != len(b.Data) {
		return false
	}
	return len(a.Data) == 0 || &a.Data[0] == &b.Data[0]
}

type normalShaderUniformBufs struct {
	posRadiusHeight  [MaxGPUNormalLights * 4]float32
	colorScale       [MaxGPUNormalLights * 4]float32
	coneFalloffBlend [MaxGPUNormalLights * 4]float32
	lightShadow      [MaxGPUNormalLights * 4]float32
	cookie           [MaxGPUNormalLights * 4]float32
	dirDirBlend      [MaxGPUDirectionalLights * 4]float32
	dirColorScale    [MaxGPUDirectionalLights * 4]float32
	dirShadowParams  [MaxGPUDirectionalLights * 4]float32
	dirShadowProj    [MaxGPUDirectionalLights * 4]float32
	dirShadowDepth   [MaxGPUDirectionalLights * 4]float32
	uniforms         core.Uniforms
}

func (b *normalShaderUniformBufs) ensureMap() core.Uniforms {
	if b.uniforms == nil {
		b.uniforms = make(core.Uniforms, 20)
	}
	return b.uniforms
}

type gpuNormalSpriteCache struct {
	diffuseSrc    *image.NRGBA
	diffusePixels *image.RGBA
	diffuseVer    uint64

	// auxSrcNormal and auxSrcSpecular are the maps packed into auxPixels: the normal map's rows first, then the specular map's from row auxSpecRow.
	auxSrcNormal   *image.NRGBA
	auxSrcSpecular *image.NRGBA
	auxPixels      *image.RGBA
	auxVer         uint64
	auxSpecRow     int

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
//
// The shader samples one light cookie per draw: the Texture of the first textured light that reaches the sprite, which every light sharing that Texture uses too. Another textured light shades as an untextured light of its Radius; NormalSprite.Draw shades such sprites on the CPU instead. Specular maps are available through NormalSprite.SpecularMap, which packs them beside the normal map.
func (s *Scene) NormalMapPaint(normalMap core.ImageSource, spriteX, spriteY, spriteW, spriteH, lightZ float32, itemMask uint32) (core.ShaderPaint, bool) {
	var bufs normalShaderUniformBufs
	paint, _, ok := s.normalMapPaintInto(&bufs, nil, normalMap, !normalMap.Empty(), -1, 0, spriteX, spriteY, spriteW, spriteH, lightZ, itemMask)
	return paint, ok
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
	// reach is the radius the shadow row covers: Radius, or the cookie's reach for a textured light.
	reach float64
}

type pendingDirShadow struct {
	dirIdx int
	row    int
	dl     *DirectionalLight
	data   dirShadowData
}

// normalMapPaintInto fills bufs and returns the shader paint. normalMap is bound as image1; hasNormal reports whether it carries normals, and a specRow >= 0 places a specular map in it from that row on. cookieConflict reports whether a textured light reaching the sprite has a Texture other than the one bound to the cookie slot.
func (s *Scene) normalMapPaintInto(bufs *normalShaderUniformBufs, cache *gpuNormalSpriteCache, normalMap core.ImageSource, hasNormalMap bool, specRow int, shininess, spriteX, spriteY, spriteW, spriteH, lightZ float32, itemMask uint32) (paint core.ShaderPaint, cookieConflict, ok bool) {
	prog, err := NormalMapShader()
	if err != nil || prog == nil {
		return core.ShaderPaint{}, false, false
	}
	if !isFinite32(spriteX) || !isFinite32(spriteY) {
		return core.ShaderPaint{}, false, false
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
	var cookieSrc core.ImageSource
	hasCookie := false
	hasTint := false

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
				!isFinite32(l.Radius) || !isFinite32(l.Intensity) || l.Intensity <= 0 {
				continue
			}
			if !itemMatchesMask(itemMask, l.ItemMask) || !l.MatchesRange(rf) {
				continue
			}
			lr, lg, lb, la := l.Color.Components()
			if la <= 0 {
				continue
			}
			textured := false
			if !l.Texture.Empty() {
				if tw, th := l.textureDimensions(); isFinite32(tw) && isFinite32(th) && tw > 0 && th > 0 {
					textured = true
				}
			}
			lx, ly, r := float64(l.X), float64(l.Y), float64(l.Radius)
			reach := r
			if textured {
				reach = float64(l.effectiveReach())
			}
			if reach <= 0 {
				continue
			}
			if cullByBounds {
				if lx+reach < sx0 || lx-reach > sx1 || ly+reach < sy0 || ly-reach > sy1 {
					continue
				}
			}
			useCookie := false
			if textured {
				switch {
				case !hasCookie:
					cookieSrc, hasCookie, useCookie = l.Texture, true, true
				case sameImageSource(cookieSrc, l.Texture):
					useCookie = true
				default:
					cookieConflict = true
				}
			}
			if !useCookie {
				reach = r
				if reach <= 0 {
					continue
				}
			} else if r <= 0 {
				// A cookie-only light shapes its shadow tint over its reach, as the light buffer does.
				r = reach
			}
			base := lightCount * 4
			bufs.posRadiusHeight[base+0] = l.X
			bufs.posRadiusHeight[base+1] = l.Y
			bufs.posRadiusHeight[base+2] = float32(r)
			if isFinite32(l.Height) && l.Height > 0 {
				bufs.posRadiusHeight[base+3] = l.Height
			} else {
				bufs.posRadiusHeight[base+3] = 0
			}

			bufs.colorScale[base+0] = float32(lr)
			bufs.colorScale[base+1] = float32(lg)
			bufs.colorScale[base+2] = float32(lb)
			bufs.colorScale[base+3] = float32(la * float64(l.Intensity))

			// The angle also rotates a cookie, so it is set for every light; only a spread in (0, 2*pi) makes a cone.
			bufs.coneFalloffBlend[base+0] = float32(l.cookieAngle())
			if l.isSpotlight() {
				bufs.coneFalloffBlend[base+1] = l.ConeSpread
			} else {
				bufs.coneFalloffBlend[base+1] = 0
			}
			bufs.coneFalloffBlend[base+2] = float32(l.effectiveFalloff())
			bufs.coneFalloffBlend[base+3] = float32(l.Blend)

			bufs.lightShadow[base+0] = -1
			bufs.lightShadow[base+1] = 0
			bufs.lightShadow[base+2] = 1
			bufs.lightShadow[base+3] = 0

			if useCookie {
				invW, invH, _, _, offX, offY := l.cookieFrame()
				bufs.cookie[base+0] = float32(invW)
				bufs.cookie[base+1] = float32(invH)
				bufs.cookie[base+2] = float32(offX)
				bufs.cookie[base+3] = float32(offY)
			} else {
				bufs.cookie[base+0] = 0
				bufs.cookie[base+1] = 0
				bufs.cookie[base+2] = 0
				bufs.cookie[base+3] = 0
			}

			if l.CastShadows && len(allOccs) > 0 {
				hasMatch := false
				for _, occ := range allOccs {
					if occluderMatchesMask(occ.LightMask, l.ShadowMask) && occluderOverlapsBox(occ, lx-reach, ly-reach, lx+reach, ly+reach) {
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
					bufs.lightShadow[base+3] = float32(polarShadowBias(reach))
					polarJobs = append(polarJobs, pendingPolarShadow{lightIdx: lightCount, row: row, l: l, reach: reach})
					if _, _, _, sa := l.ShadowColor.Components(); sa > 0 {
						hasTint = true
					}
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
					if _, _, _, sa := dl.ShadowColor.Components(); sa > 0 {
						hasTint = true
					}
				}
			}

			dirCount++
		}
	}

	// The tint row follows the shadow rows: texel x holds point light x's premultiplied ShadowColor, and texel MaxGPUNormalLights+j directional light j's. Without it, the row index lies outside the atlas, which reads as transparent.
	tintRow := -1
	if hasTint {
		tintRow = shadowRowCount
		shadowRowCount++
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
				lx, ly, r := float64(job.l.X), float64(job.l.Y), job.reach
				segs := appendOccluderSegmentsForMaskInBox(segScratch[:0], allOccs, job.l.ShadowMask, lx-r, ly-r, lx+r, ly+r)
				row := buildPolarShadowRow(lx, ly, r, segs)
				writeRowToRGBA(atlas, job.row, &row.dist)
				if tintRow >= 0 {
					atlas.SetRGBA(job.lightIdx, tintRow, premultipliedTint(job.l.ShadowColor))
				}
			}
			for _, job := range dirJobs {
				writeRowToRGBA(atlas, job.row, &job.data.fStart)
				writeRowToRGBA(atlas, job.row+1, &job.data.fEnd)
				if tintRow >= 0 {
					atlas.SetRGBA(MaxGPUNormalLights+job.dirIdx, tintRow, premultipliedTint(job.dl.ShadowColor))
				}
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
		img1 = normalMap
		if hasNormalMap {
			hasNormal = 1
		}
	}
	hasSpecular := float32(0)
	if specRow >= 0 && !normalMap.Empty() {
		hasSpecular = 1
	}
	img3 := clearImageSource()
	if hasCookie {
		img3 = cookieSrc
	}

	u := bufs.ensureMap()
	u["Ambient"] = ambient
	u["SpritePos"] = []float32{spriteX, spriteY}
	u["DefaultLightZ"] = lightZ
	u["LightCount"] = float32(lightCount)
	u["DirLightCount"] = float32(dirCount)
	u["HasNormalMap"] = hasNormal
	u["HasSpecularMap"] = hasSpecular
	u["SpecularRow"] = float32(max(specRow, 0))
	u["Shininess"] = float32(effectiveShininess(shininess))
	u["ShadowTintRow"] = float32(tintRow)
	u["LightPosRadiusHeight"] = bufs.posRadiusHeight[:lightCount*4]
	u["LightColorScale"] = bufs.colorScale[:lightCount*4]
	u["LightConeFalloffBlend"] = bufs.coneFalloffBlend[:lightCount*4]
	u["LightShadowParams"] = bufs.lightShadow[:lightCount*4]
	u["LightCookie"] = bufs.cookie[:lightCount*4]
	u["DirLightDirBlend"] = bufs.dirDirBlend[:dirCount*4]
	u["DirLightColorScale"] = bufs.dirColorScale[:dirCount*4]
	u["DirShadowParams"] = bufs.dirShadowParams[:dirCount*4]
	u["DirShadowProj"] = bufs.dirShadowProj[:dirCount*4]
	u["DirShadowDepth"] = bufs.dirShadowDepth[:dirCount*4]

	return prog.Paint(u, img1, img2, img3), cookieConflict, true
}

// premultipliedTint returns c premultiplied by its alpha, the form the shader blends a shadow tint in.
func premultipliedTint(c core.Color) color.RGBA {
	r, g, b, a := c.Components()
	return color.RGBA{R: uint8(r*a*255 + 0.5), G: uint8(g*a*255 + 0.5), B: uint8(b*a*255 + 0.5), A: uint8(a*255 + 0.5)}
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
		mix32(uint32(p.lightIdx))
		mixF32(p.l.X)
		mixF32(p.l.Y)
		mixF32(float32(p.reach))
		mix32(p.l.ShadowMask)
		mix32(uint32(p.l.ShadowColor))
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
		mix32(uint32(d.dirIdx))
		mix32(uint32(d.dl.ShadowColor))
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

// gpuNormalSources are the textures NormalSprite binds to the normal-map shader: the diffuse image, and aux holding the normal map's rows followed, from row specRow (-1 without one), by the specular map's.
type gpuNormalSources struct {
	diffuse   core.ImageSource
	aux       core.ImageSource
	hasNormal bool
	specRow   int
	w, h      float32
}

func (ns *NormalSprite) ensureGPUTextures() (gpuNormalSources, bool) {
	if ns == nil || ns.Diffuse == nil {
		return gpuNormalSources{}, false
	}
	rect := ns.Diffuse.Bounds()
	iw, ih := rect.Dx(), rect.Dy()
	if iw <= 0 || ih <= 0 {
		return gpuNormalSources{}, false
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
	src := gpuNormalSources{
		diffuse: core.ImageSource{
			Pixels:  c.diffusePixels,
			Version: c.diffuseVer,
			Size:    core.Size{Width: core.Points(iw), Height: core.Points(ih)},
		},
		specRow: -1,
		w:       float32(iw),
		h:       float32(ih),
	}

	normal := ns.NormalMap
	if normal != nil && normal.Bounds().Empty() {
		normal = nil
	}
	specular := ns.SpecularMap
	if specular != nil && specular.Bounds().Empty() {
		specular = nil
	}
	if normal == nil && specular == nil {
		c.auxSrcNormal, c.auxSrcSpecular = nil, nil
		c.dirty = false
		return src, true
	}
	var nw, nh, sw, sh int
	if normal != nil {
		nw, nh = normal.Bounds().Dx(), normal.Bounds().Dy()
	}
	if specular != nil {
		sw, sh = specular.Bounds().Dx(), specular.Bounds().Dy()
	}
	auxRect := image.Rect(0, 0, max(nw, sw), nh+sh)
	if c.dirty || c.auxSrcNormal != normal || c.auxSrcSpecular != specular || c.auxPixels == nil || c.auxPixels.Rect != auxRect || c.auxSpecRow != nh {
		if c.auxPixels == nil || c.auxPixels.Rect != auxRect {
			c.auxPixels = image.NewRGBA(auxRect)
		} else {
			clear(c.auxPixels.Pix)
		}
		if normal != nil {
			nrgbaToPremultipliedRGBA(c.auxPixels.SubImage(image.Rect(0, 0, nw, nh)).(*image.RGBA), normal)
		}
		if specular != nil {
			nrgbaToPremultipliedRGBA(c.auxPixels.SubImage(image.Rect(0, nh, sw, nh+sh)).(*image.RGBA), specular)
		}
		c.auxSrcNormal, c.auxSrcSpecular, c.auxSpecRow = normal, specular, nh
		c.auxVer++
	}
	c.dirty = false
	src.aux = core.ImageSource{
		Pixels:  c.auxPixels,
		Version: c.auxVer,
		Size:    core.Size{Width: core.Points(auxRect.Dx()), Height: core.Points(auxRect.Dy())},
	}
	src.hasNormal = normal != nil
	if specular != nil {
		src.specRow = nh
	}
	return src, true
}

func (ns *NormalSprite) drawGPU(d *core.Drawing, scene *Scene) bool {
	src, ok := ns.ensureGPUTextures()
	if !ok {
		return false
	}
	paint, cookieConflict, ok := scene.normalMapPaintInto(&ns.gpuBufs, &ns.gpuCache, src.aux, src.hasNormal, src.specRow, ns.Shininess, ns.X, ns.Y, src.w, src.h, ns.LightZ, ns.effectiveItemMask())
	if !ok || cookieConflict {
		return false
	}
	d.SetShader(paint)
	d.DrawImage(src.diffuse, ns.X, ns.Y)
	d.ClearShader()
	return true
}
