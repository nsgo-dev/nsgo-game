package postfx

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// MaxDistortionRegions is the maximum number of DistortRegion entries evaluated
// per frame by DistortionEffect.
const MaxDistortionRegions = 16

// DistortKind selects how a screen-reading region offsets pixels behind it.
type DistortKind uint8

const (
	DistortRing DistortKind = iota
	DistortNoise
	DistortNormal
	DistortMirror
)

// DistortRegion describes one region in InputSize() frame pixels (Center, Radius, Width,
// and Strength are all measured in frame pixels when consumed by DistortionEffect).
// Regions are evaluated in insertion order and copied by Distortion.Set for deterministic frame setup.
type DistortRegion struct {
	Kind     DistortKind
	Center   core.Point
	Radius   float32
	Width    float32
	Strength float32
	Texture  core.ImageSource
	Flip     bool
}

// Distortion stores screen-reading regions for a frame. It is intentionally a
// data source that can be consumed by a renderer or shader pass without touching
// simulation state.
type Distortion struct {
	max     int
	regions []DistortRegion
}

// NewDistortion creates a bounded region collection. A non-positive max uses 1.
func NewDistortion(max int) *Distortion {
	if max <= 0 {
		max = 1
	}
	return &Distortion{max: max}
}

// Set replaces the regions, truncating deterministically at the configured cap.
func (d *Distortion) Set(regions []DistortRegion) {
	if d == nil {
		return
	}
	d.regions = slices.Clone(regions)
	if len(d.regions) > d.max {
		d.regions = d.regions[:d.max]
	}
}

// Regions returns a copy of the current frame's regions.
func (d *Distortion) Regions() []DistortRegion {
	if d == nil {
		return nil
	}
	return slices.Clone(d.regions)
}

// Texture returns the first non-zero normal-map Texture attached to an active
// DistortNormal region in d (within MaxDistortionRegions), or a zero ImageSource when none is set.
func (d *Distortion) Texture() core.ImageSource {
	if d == nil {
		return core.ImageSource{}
	}
	n := min(len(d.regions), MaxDistortionRegions)
	for _, r := range d.regions[:n] {
		if r.Kind == DistortNormal && !isZeroImageSource(r.Texture) {
			return r.Texture
		}
	}
	return core.ImageSource{}
}

// MaxSampleOffset returns the peak finite displacement magnitude across d's active
// regions (within MaxDistortionRegions), including DistortMirror reflection reach
// (2*band + |Strength|), for sizing Over / OverScreen capture margins.
func (d *Distortion) MaxSampleOffset() float64 {
	if d == nil {
		return 0
	}
	n := min(len(d.regions), MaxDistortionRegions)
	var peak float64
	for _, r := range d.regions[:n] {
		s := math.Abs(float64(finiteFloat32(r.Strength)))
		reach := s
		if r.Kind == DistortMirror {
			band := float64(finiteFloat32(r.Width))
			if !(band > 0) {
				rad := float64(finiteFloat32(r.Radius))
				band = math.Max(rad, 16)
			}
			reach = 2*band + s
		}
		if !math.IsNaN(reach) && !math.IsInf(reach, 0) && reach > peak {
			peak = reach
		}
	}
	return peak
}

// Uniforms packs up to MaxDistortionRegions regions from d together with animation
// time (in seconds) into core.Uniforms for DistortionEffect. All non-finite values
// are sanitized deterministically so GPU shaders and CPU Reference match.
func (d *Distortion) Uniforms(timeSec float64) core.Uniforms {
	t := timeSec
	if math.IsNaN(t) || math.IsInf(t, 0) {
		t = 0
	}
	if t > 1e4 || t < -1e4 {
		t = math.Mod(t, 1e4)
	}
	geom := make([]float32, MaxDistortionRegions*4)
	params := make([]float32, MaxDistortionRegions*4)
	if d == nil || len(d.regions) == 0 {
		return core.Uniforms{
			"RegionCount":  float32(0),
			"Time":         float32(t),
			"RegionGeom":   geom,
			"RegionParams": params,
		}
	}
	n := min(len(d.regions), MaxDistortionRegions)
	for i := range n {
		r := d.regions[i]
		cx := finiteFloat32(float32(r.Center.X))
		cy := finiteFloat32(float32(r.Center.Y))
		rad := finiteFloat32(r.Radius)
		wid := finiteFloat32(r.Width)
		str := finiteFloat32(r.Strength)
		flip := float32(0)
		if r.Flip {
			flip = 1
		}
		hasTex := float32(0)
		if r.Kind == DistortNormal && !isZeroImageSource(r.Texture) {
			hasTex = 1
		}
		base := i * 4
		geom[base+0] = cx
		geom[base+1] = cy
		geom[base+2] = rad
		geom[base+3] = wid
		params[base+0] = float32(r.Kind)
		params[base+1] = str
		params[base+2] = flip
		params[base+3] = hasTex
	}
	return core.Uniforms{
		"RegionCount":  float32(n),
		"Time":         float32(t),
		"RegionGeom":   geom,
		"RegionParams": params,
	}
}

// distortionSource is DistortionEffect's Kage program supporting all four DistortKind
// modes (DistortRing shockwave, DistortNoise heat haze, DistortNormal refraction,
// DistortMirror water reflection) with bounded region packing and UV clamping.
const distortionSource = `package main

// RegionCount is the active region count, clamped to [0, 16].
var RegionCount float

// Time is the animation clock in seconds for DistortNoise and DistortMirror ripples.
var Time float

// RegionGeom holds (Center.X, Center.Y, Radius, Width) per region.
var RegionGeom [16]vec4

// RegionParams holds (Kind, Strength, Flip, HasNormalTex) per region.
var RegionParams [16]vec4

func finDistort(v float) float {
	if !(v > -1e30 && v < 1e30) {
		return 0.0
	}
	return v
}

func Effect(pos vec2) vec4 {
	size := InputSize()
	if !(size.x > 0.0 && size.y > 0.0) {
		return Input(pos)
	}
	count := RegionCount
	if !(count > 0.0) {
		return Input(pos)
	}
	if count > 16.0 {
		count = 16.0
	}
	tm := finDistort(Time)
	if tm > 1e4 {
		tm = 1e4
	}
	if tm < -1e4 {
		tm = -1e4
	}
	phase := tm * 3.0

	offset := vec2(0.0, 0.0)
	tsize := TextureSize()
	hasTexSize := tsize.x >= 1.0 && tsize.y >= 1.0

	for i := 0; i < 16; i++ {
		if float(i) >= count {
			break
		}
		g := RegionGeom[i]
		p := RegionParams[i]
		cx := finDistort(g.x)
		cy := finDistort(g.y)
		rad := finDistort(g.z)
		wid := finDistort(g.w)
		kind := finDistort(p.x)
		str := finDistort(p.y)
		flip := finDistort(p.z)
		hasTex := finDistort(p.w)

		if kind < 0.5 {
			// DistortRing (0): shockwave ring around Center with Radius and band Width.
			if !(rad > 0.0) || str == 0.0 {
				continue
			}
			band := wid
			if !(band > 0.0) {
				band = max(rad*0.25, 1.0)
			}
			d := pos - vec2(cx, cy)
			dist := length(d)
			ringDist := abs(dist - rad)
			if ringDist < band && dist > 0.0001 {
				t := 1.0 - ringDist/band
				falloff := t * t * (3.0 - 2.0*t)
				dir := d / dist
				if flip > 0.5 {
					dir = -dir
				}
				offset += dir * (str * falloff)
			}
		} else if kind < 1.5 {
			// DistortNoise (1): animated heat-haze turbulence inside Radius.
			if !(rad > 0.0) || str == 0.0 {
				continue
			}
			d := pos - vec2(cx, cy)
			dist := length(d)
			if dist < rad {
				t := 1.0 - dist/rad
				falloff := t * t * (3.0 - 2.0*t)
				wl := wid
				if !(wl > 0.5) {
					wl = max(rad*0.25, 8.0)
				}
				freq := 6.2831853 / wl
				nx := sin(pos.y*freq+phase)*0.6 + sin((pos.x+pos.y)*freq*0.7-phase*1.3)*0.4
				ny := cos(pos.x*freq-phase*0.9)*0.6 + cos((pos.x-pos.y)*freq*0.7+phase*1.1)*0.4
				offset += vec2(nx, ny) * (str * falloff)
			}
		} else if kind < 2.5 {
			// DistortNormal (2): normal-map refraction (or analytical lens bump without texture).
			if !(rad > 0.0) || str == 0.0 {
				continue
			}
			rx := rad
			ry := rad
			if wid > 0.0 {
				ry = wid
			}
			rel := vec2((pos.x-cx)/rx, (pos.y-cy)/ry)
			r2 := dot(rel, rel)
			if r2 < 1.0 {
				t := 1.0 - sqrt(r2)
				falloff := t * t * (3.0 - 2.0*t)
				nxy := rel
				if hasTex > 0.5 && hasTexSize {
					tlo := vec2(0.5, 0.5)
					thi := max(tsize-vec2(0.5, 0.5), tlo)
					tpos := clamp((rel*0.5+vec2(0.5, 0.5))*tsize, tlo, thi)
					ns := Texture(tpos)
					if ns.a > 0.001 {
						raw := clamp(ns.rgb/ns.a, 0.0, 1.0)
						nxy = raw.xy*2.0 - vec2(1.0, 1.0)
					} else {
						nxy = vec2(0.0, 0.0)
					}
				}
				if flip > 0.5 {
					nxy.y = -nxy.y
				}
				offset += nxy * (str * falloff)
			}
		} else {
			// DistortMirror (3): water / mirror reflection band across Center.Y (or Center.X when Flip).
			band := wid
			if !(band > 0.0) {
				band = max(rad, 16.0)
			}
			if flip > 0.5 {
				inBand := pos.x >= cx && pos.x < cx+band
				inSpan := !(rad > 0.0) || abs(pos.y-cy) <= rad
				if inBand && inSpan {
					refX := 2.0*cx - pos.x
					rippleY := 0.0
					if str != 0.0 {
						rippleY = sin((pos.x-cx)*0.5+phase) * str
					}
					offset += vec2(refX-pos.x, rippleY)
				}
			} else {
				inBand := pos.y >= cy && pos.y < cy+band
				inSpan := !(rad > 0.0) || abs(pos.x-cx) <= rad
				if inBand && inSpan {
					refY := 2.0*cy - pos.y
					rippleX := 0.0
					if str != 0.0 {
						rippleX = sin((pos.y-cy)*0.5+phase) * str
					}
					offset += vec2(rippleX, refY-pos.y)
				}
			}
		}
	}

	if offset.x == 0.0 && offset.y == 0.0 {
		return Input(pos)
	}
	lo := vec2(0.5, 0.5)
	hi := max(size-vec2(0.5, 0.5), lo)
	return Input(clamp(pos+offset, lo, hi))
}
`

// DistortionEffect returns a screen-reading distortion shader pass consuming a Distortion
// collection across all four DistortKind modes. All region coordinates (Center, Radius,
// Width, and Strength) are interpreted in InputSize() frame pixels:
//
//   - DistortRing: radial shockwave ring centered at Center with Radius and band Width.
//   - DistortNoise: animated heat-haze turbulence inside Radius.
//   - DistortNormal: tangent-space normal-map refraction (using Texture when bound, or a
//     smooth radial bump fallback when no normal texture is provided).
//   - DistortMirror: horizontal water reflection band below Center.Y (or vertical mirror
//     band right of Center.X when Flip is true), with optional wave ripple via Strength.
//
// Pass d.Uniforms(timeSec) as the effect's uniforms each frame (and d.Texture() via
// Textures / TexturesFunc when normal-map textures change). Passing a nil Distortion
// is safe and produces an active pass driven by whatever Uniforms are supplied.
func DistortionEffect(d *Distortion) Effect {
	return Effect{
		Name:            "distortion",
		Source:          distortionSource,
		Reference:       distortionReference,
		Texture:         d.Texture(),
		MaxSampleOffset: d.MaxSampleOffset(),
	}
}

func distortionReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	w, h := in.Size()
	if !(w > 0 && h > 0) {
		return in.At(x, y)
	}
	count := Float(u, "RegionCount")
	if !(count > 0) {
		return in.At(x, y)
	}
	if count > MaxDistortionRegions {
		count = MaxDistortionRegions
	}
	tm := finite64(Float(u, "Time"))
	if tm > 1e4 {
		tm = 1e4
	}
	if tm < -1e4 {
		tm = -1e4
	}
	phase := tm * 3.0

	geom := floats(u, "RegionGeom", MaxDistortionRegions*4)
	params := floats(u, "RegionParams", MaxDistortionRegions*4)

	var ox, oy float64
	tw, th := in.TextureSize()
	hasTexSize := tw >= 1 && th >= 1

	for i := range MaxDistortionRegions {
		if float64(i) >= count {
			break
		}
		base := i * 4
		cx := finite64(geom[base+0])
		cy := finite64(geom[base+1])
		rad := finite64(geom[base+2])
		wid := finite64(geom[base+3])
		kind := finite64(params[base+0])
		str := finite64(params[base+1])
		flip := finite64(params[base+2])
		hasTex := finite64(params[base+3])

		if kind < 0.5 {
			if !(rad > 0) || str == 0 {
				continue
			}
			band := wid
			if !(band > 0) {
				band = math.Max(rad*0.25, 1)
			}
			dx, dy := x-cx, y-cy
			dist := math.Hypot(dx, dy)
			ringDist := math.Abs(dist - rad)
			if ringDist < band && dist > 0.0001 {
				t := 1 - ringDist/band
				falloff := t * t * (3 - 2*t)
				dirX, dirY := dx/dist, dy/dist
				if flip > 0.5 {
					dirX, dirY = -dirX, -dirY
				}
				ox += dirX * (str * falloff)
				oy += dirY * (str * falloff)
			}
		} else if kind < 1.5 {
			if !(rad > 0) || str == 0 {
				continue
			}
			dx, dy := x-cx, y-cy
			dist := math.Hypot(dx, dy)
			if dist < rad {
				t := 1 - dist/rad
				falloff := t * t * (3 - 2*t)
				wl := wid
				if !(wl > 0.5) {
					wl = math.Max(rad*0.25, 8)
				}
				freq := 6.2831853 / wl
				nx := math.Sin(y*freq+phase)*0.6 + math.Sin((x+y)*freq*0.7-phase*1.3)*0.4
				ny := math.Cos(x*freq-phase*0.9)*0.6 + math.Cos((x-y)*freq*0.7+phase*1.1)*0.4
				ox += nx * (str * falloff)
				oy += ny * (str * falloff)
			}
		} else if kind < 2.5 {
			if !(rad > 0) || str == 0 {
				continue
			}
			rx, ry := rad, rad
			if wid > 0 {
				ry = wid
			}
			relX, relY := (x-cx)/rx, (y-cy)/ry
			r2 := relX*relX + relY*relY
			if r2 < 1 {
				t := 1 - math.Sqrt(r2)
				falloff := t * t * (3 - 2*t)
				nx, ny := relX, relY
				if hasTex > 0.5 && hasTexSize {
					tmaxX, tmaxY := math.Max(tw-0.5, 0.5), math.Max(th-0.5, 0.5)
					tx := clampRange((relX*0.5+0.5)*tw, 0.5, tmaxX)
					ty := clampRange((relY*0.5+0.5)*th, 0.5, tmaxY)
					ns := in.TextureAt(tx, ty)
					if ns[3] > 0.001 {
						nx = clamp01(ns[0]/ns[3])*2 - 1
						ny = clamp01(ns[1]/ns[3])*2 - 1
					} else {
						nx, ny = 0, 0
					}
				}
				if flip > 0.5 {
					ny = -ny
				}
				ox += nx * (str * falloff)
				oy += ny * (str * falloff)
			}
		} else {
			band := wid
			if !(band > 0) {
				band = math.Max(rad, 16)
			}
			if flip > 0.5 {
				inBand := x >= cx && x < cx+band
				inSpan := !(rad > 0) || math.Abs(y-cy) <= rad
				if inBand && inSpan {
					refX := 2*cx - x
					rippleY := 0.0
					if str != 0 {
						rippleY = math.Sin((x-cx)*0.5+phase) * str
					}
					ox += refX - x
					oy += rippleY
				}
			} else {
				inBand := y >= cy && y < cy+band
				inSpan := !(rad > 0) || math.Abs(x-cx) <= rad
				if inBand && inSpan {
					refY := 2*cy - y
					rippleX := 0.0
					if str != 0 {
						rippleX = math.Sin((y-cy)*0.5+phase) * str
					}
					ox += rippleX
					oy += refY - y
				}
			}
		}
	}

	if ox == 0 && oy == 0 {
		return in.At(x, y)
	}
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	return in.At(clampRange(x+ox, 0.5, maxX), clampRange(y+oy, 0.5, maxY))
}
