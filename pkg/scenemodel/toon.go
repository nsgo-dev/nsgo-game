package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Cel shading on Renderer's lit path (#3217). A part whose material is MaterialToon draws, in ShadingLit, with a pipeline made from the toon fragment stage below on the same prelude and bind group layouts as ShaderWGSL, so it shares the scene's lights, shadows, fog, exposure and tone mapping with the PBR parts. The pipelines are made per pipeline group on the first toon part that needs them, so a scene without toon parts compiles none.

// toonPipelineBit is set in the render3d.DrawItem PipelineID of a part Renderer draws with cel shading (drawsToon); the bits below it are DrawPipeline's, mirroredPipeline, normalMapPipelineBit and coloredPipelineBit.
const toonPipelineBit uint32 = 512

// drawsToon reports whether Renderer draws a part with m with cel shading in ShadingLit: m is MaterialToon, not Unlit, not transmissive (the transmissive shader keeps PBR shading) and has no custom Shader.
func drawsToon(m *Material) bool {
	return m.Shading == MaterialToon && !m.Unlit && !drawsTransmission(m) && m.Shader == nil && m.ShaderGraph == nil
}

// sceneToonDrawUniformSize is the size of the draw uniform of a part registered with cel shading: the sceneDrawUniformSize bytes every part has (render3d's PBR draw uniform and draw_ext) followed by toon_rim and toon_ext (toonDrawExt), which hold the rim's color, edge and softness and the ramp flag the packed fields have no room for (#4233).
const sceneToonDrawUniformSize = sceneDrawUniformSize + 32

// toonDrawUniformWGSL replaces the prelude's PBRDrawUniform declaration in the toon shader with one that adds toon_rim and toon_ext after draw_ext, at sceneDrawUniformSize, where encodePartDrawUniform writes toonDrawExt.
const (
	pbrDrawUniformTailWGSL  = "\text_params: vec4<f32>,\n\tdraw_ext: vec4<f32>,\n}\n\n@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;"
	toonDrawUniformTailWGSL = "\text_params: vec4<f32>,\n\tdraw_ext: vec4<f32>,\n\ttoon_rim: vec4<f32>,\n\ttoon_ext: vec4<f32>,\n}\n\n@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;"
)

// drawExtParamsOffset is the byte offset of ext_params in the PBRDrawUniform block: clearcoat, clearcoat roughness, transmission and IOR for a PBR part, which a toon part draws without, so the toon shader reads its shadow color and smoothness there.
const drawExtParamsOffset = 208

// drawToonSpecularOffset is the byte offset of normal_matrix's fourth column in the PBRDrawUniform block. Every shader multiplies normal_matrix by a direction whose w is 0 and keeps the result's xyz, so that column never reaches a result, and the toon shader reads a toon part's specular there (toonSpecularParams).
const drawToonSpecularOffset = 64 + 3*16

// toonSpecularDefaultSize is the SpecularSize Renderer draws for 0 or NaN.
const toonSpecularDefaultSize = 0.5

// toonEdges returns t's band count (render3d.DefaultToonBands when outside [render3d.MinToonBands, render3d.MaxToonBands]) and the N·L of its first band edge: t.Threshold clamped to [-1, 0.999], or 1/bands when it is nil or NaN.
func toonEdges(t ToonShading) (bands int, threshold float32) {
	bands = t.Bands
	if bands < render3d.MinToonBands || bands > render3d.MaxToonBands {
		bands = render3d.DefaultToonBands
	}
	threshold = 1 / float32(bands)
	if t.Threshold != nil && !math.IsNaN(float64(*t.Threshold)) {
		threshold = min(max(*t.Threshold, -1), 0.999)
	}
	return bands, threshold
}

// toonUnit returns v clamped to [0, 1], NaN as 0.
func toonUnit(v float32) float32 {
	if math.IsNaN(float64(v)) {
		return 0
	}
	return min(max(v, 0), 1)
}

// toonKeyOnlyBit is set in toonDrawParams when t.ShadowColorKeyOnly is.
const toonKeyOnlyBit uint32 = 8

// toonDrawParams packs t's band count (toonEdges) minus 1 into the low 3 bits of the draw uniform's visibility.w, which the toon shader reads in place of the occlusion strength, t.ShadowColorKeyOnly into bit 3 (toonKeyOnlyBit), its rim strength, clamped to 0..1, as a 12-bit unorm into bits 4-15, and the N·L of its first band edge, mapped from [-1, 1] to a 16-bit unorm, into the high 16 bits.
func toonDrawParams(t ToonShading) uint32 {
	bands, threshold := toonEdges(t)
	rim := uint32(math.Round(float64(toonUnit(t.Rim)) * 4095))
	edge := uint32(math.Round(float64(threshold+1) / 2 * 65535))
	out := uint32(bands-1) | rim<<4 | edge<<16
	if t.ShadowColorKeyOnly {
		out |= toonKeyOnlyBit
	}
	return out
}

// toonExtParams returns the ext_params the toon shader reads: t's shadow color, each channel finite and at least 0, and its smoothness clamped to [0, 0.5].
func toonExtParams(t ToonShading) [4]float32 {
	var out [4]float32
	for i, c := range [3]float32{t.ShadowColor.X, t.ShadowColor.Y, t.ShadowColor.Z} {
		if !math.IsNaN(float64(c)) && !math.IsInf(float64(c), 0) && c > 0 {
			out[i] = c
		}
	}
	out[3] = min(toonUnit(t.Smoothness), 0.5)
	return out
}

// toonSpecularShape returns the highlight size, edge smoothness and strand mode Renderer draws t's specular with: SpecularSize clamped to [0, 1], 0 or NaN becoming toonSpecularDefaultSize, quantized to 12 bits, and SpecularSmoothness clamped to [0, 0.5] and quantized to 11 bits, as toonSpecularParams packs them.
func toonSpecularShape(t ToonShading) (size, smooth float32, strands bool) {
	size = toonUnit(t.SpecularSize)
	if size == 0 {
		size = toonSpecularDefaultSize
	}
	size = float32(math.Round(float64(size)*4095)) / 4095
	smooth = float32(math.Round(float64(min(toonUnit(t.SpecularSmoothness), 0.5))*2*2047)) / (2 * 2047)
	return size, smooth, t.SpecularStrands
}

// toonSpecularParams returns the vec4 the toon shader reads at drawToonSpecularOffset: t's specular color in xyz, each channel finite and at least 0, and in w, as a float holding an integer below 2^24, toonSpecularShape's size as a 12-bit unorm in bits 0-11, its smoothness times 2 as an 11-bit unorm in bits 12-22 and the strand mode in bit 23.
func toonSpecularParams(t ToonShading) [4]float32 {
	var out [4]float32
	for i, c := range [3]float32{t.Specular.X, t.Specular.Y, t.Specular.Z} {
		if !math.IsNaN(float64(c)) && !math.IsInf(float64(c), 0) && c > 0 {
			out[i] = c
		}
	}
	size, smooth, strands := toonSpecularShape(t)
	bits := uint32(math.Round(float64(size)*4095)) | uint32(math.Round(float64(smooth)*2*2047))<<12
	if strands {
		bits |= 1 << 23
	}
	out[3] = float32(bits)
	return out
}

// drawToonFaceOffsets are the byte offsets of the w components of normal_matrix's first three columns in the PBRDrawUniform block. Every shader keeps only the xyz of normal_matrix times a direction, so these never reach a result either, and the toon shader reads a toon part's face shadow there (toonFaceParams).
var drawToonFaceOffsets = [3]int{64 + 12, 64 + 16 + 12, 64 + 32 + 12}

// toonFaceDefaultForward and toonFaceDefaultRight are the head axes a zero ToonFaceShadow.Forward and Right stand for: a glTF character's, facing +Z with +Y up.
var (
	toonFaceDefaultForward = math3d.Vec3{Z: 1}
	toonFaceDefaultRight   = math3d.Vec3{X: -1}
)

// toonRimShape returns the edge and softness Renderer draws t's rim with: RimThreshold clamped to [0, 1] and RimSmoothness clamped to [0, 0.5], nil or NaN taking resource.DefaultToonRimThreshold and resource.DefaultToonRimSmoothness.
func toonRimShape(t ToonShading) (threshold, smooth float32) {
	threshold, smooth = resource.DefaultToonRimThreshold, resource.DefaultToonRimSmoothness
	if v := t.RimThreshold; v != nil && !math.IsNaN(float64(*v)) {
		threshold = min(max(*v, 0), 1)
	}
	if v := t.RimSmoothness; v != nil && !math.IsNaN(float64(*v)) {
		smooth = min(max(*v, 0), 0.5)
	}
	return threshold, smooth
}

// toonRimColor returns the linear color Renderer draws t's cel rim in: CelRimColor with each channel finite and at least 0, white when that leaves it black.
func toonRimColor(t ToonShading) math3d.Vec3 {
	var c [3]float32
	for i, v := range [3]float32{t.CelRimColor.X, t.CelRimColor.Y, t.CelRimColor.Z} {
		if !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) && v > 0 {
			c[i] = v
		}
	}
	if c == [3]float32{} {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
}

// toonRim returns the light the toon shader's rim adds at a surface whose unit normal and unit direction to the eye have dot product ndv: t's rim color times its strength, quantized as toonDrawParams packs it, times the rim's step across toonRimShape's edge of 1 - N·V, hard when the softness is 0.
func toonRim(t ToonShading, ndv float32) math3d.Vec3 {
	strength := float32(math.Round(float64(toonUnit(t.Rim))*4095)) / 4095
	if strength <= 0 {
		return math3d.Vec3{}
	}
	threshold, smooth := toonRimShape(t)
	x := 1 - min(max(ndv, 0), 1)
	var f float32
	if smooth <= 1e-5 {
		if x >= threshold {
			f = 1
		}
	} else {
		f = smoothstep32(threshold-smooth, threshold+smooth, x)
	}
	return toonRimColor(t).Scale(strength * f)
}

// toonRampCoord returns the U at which the toon shader reads t's ramp for a light at ndl = N·L (unclamped) with filtered shadow visibility shadowVis, on a part without a face shadow map: clamp(ndl, 0, 1), or ndl * 0.5 + 0.5 with t.RampFullRange, times the share of the light the cast shadow leaves (toonShadowStep at t's smoothness), so a shadowed surface reads the ramp's left end.
func toonRampCoord(t ToonShading, ndl, shadowVis float32) float32 {
	if t.RampFullRange {
		ndl = ndl*0.5 + 0.5
	}
	return min(max(ndl, 0), 1) * toonShadowStep(shadowVis, toonExtParams(t)[3])
}

// toonRampMap returns the ramp Renderer binds in m's metallic-roughness slot, which the toon shader does not otherwise sample: m.Toon.Ramp when Renderer draws m with cel shading, nil otherwise.
func toonRampMap(m *Material) *Texture {
	if !drawsToon(m) {
		return nil
	}
	return m.Toon.Ramp
}

// toonDrawExt returns the toon_rim and toon_ext vectors the toon shader reads after ext_params for material m: toonRimColor in toon_rim.xyz and toonRimShape's edge in its w, the softness in toon_ext.x and 1, or 2 with RampFullRange, in toon_ext.y when m has a ramp Renderer draws (toonRampMap).
func toonDrawExt(m *Material) (rim, ext [4]float32) {
	c := toonRimColor(m.Toon)
	threshold, smooth := toonRimShape(m.Toon)
	rim = [4]float32{c.X, c.Y, c.Z, threshold}
	ext[0] = smooth
	if toonRampMap(m) != nil {
		ext[1] = 1
		if m.Toon.RampFullRange {
			ext[1] = 2
		}
	}
	return rim, ext
}

// toonFaceMap returns the face shadow map Renderer binds in m's occlusion slot, which the toon shader does not otherwise sample: m.Toon.FaceShadow.Map when Renderer draws m with cel shading, nil otherwise.
func toonFaceMap(m *Material) *Texture {
	if !drawsToon(m) {
		return nil
	}
	return m.Toon.FaceShadow.Map
}

// toonFaceNode returns the node whose axes a part drawn at n gives its face shadow's Forward and Right in: the first node named name in the subtree of n, then of each of n's ancestors, nearest first, or n when name is empty or no such node has it.
func toonFaceNode(n *scene3d.Node, name string) *scene3d.Node {
	if name == "" {
		return n
	}
	var prev *scene3d.Node
	for a := n; a != nil; prev, a = a, a.Parent() {
		if a.Name == name {
			return a
		}
		for _, c := range a.Children() {
			if c == prev {
				continue
			}
			if found := c.FindByName(name); found != nil {
				return found
			}
		}
	}
	return n
}

// octEncode24 packs unit direction v into an integer below 2^24, a float32 holds exactly, as two 12-bit unorm octahedral coordinates, x in bits 0-11 and y in bits 12-23.
func octEncode24(v math3d.Vec3) float32 {
	s := float32(math.Abs(float64(v.X)) + math.Abs(float64(v.Y)) + math.Abs(float64(v.Z)))
	px, py := v.X/s, v.Y/s
	if v.Z < 0 {
		px, py = (1-float32(math.Abs(float64(py))))*signNonZero(px), (1-float32(math.Abs(float64(px))))*signNonZero(py)
	}
	qx := uint32(math.Round(float64(min(max(px*0.5+0.5, 0), 1)) * 4095))
	qy := uint32(math.Round(float64(min(max(py*0.5+0.5, 0), 1)) * 4095))
	return float32(qx | qy<<12)
}

// octDecode24 returns the unit direction octEncode24 packed into bits, as the toon shader's sm_toon_oct_decode does.
func octDecode24(bits float32) math3d.Vec3 {
	b := uint32(bits)
	ex := float32(b&4095)/4095*2 - 1
	ey := float32(b>>12)/4095*2 - 1
	v := math3d.Vec3{X: ex, Y: ey, Z: 1 - float32(math.Abs(float64(ex))) - float32(math.Abs(float64(ey)))}
	if v.Z < 0 {
		v.X, v.Y = (1-float32(math.Abs(float64(ey))))*signNonZero(ex), (1-float32(math.Abs(float64(ex))))*signNonZero(ey)
	}
	return v.Norm()
}

// signNonZero returns -1 for a negative v and 1 otherwise, 0 included.
func signNonZero(v float32) float32 {
	if v < 0 {
		return -1
	}
	return 1
}

// toonFaceSmoothness returns f's Smoothness clamped to [0, 0.5], NaN as 0, quantized to the 11 bits toonFaceParams packs it in.
func toonFaceSmoothness(f ToonFaceShadow) float32 {
	return float32(math.Round(float64(min(toonUnit(f.Smoothness), 0.5))*2*2047)) / (2 * 2047)
}

// toonFaceAxes returns the unit world-space head forward and right directions Renderer shades f with when its Forward and Right are in the space of axes: each through axes' upper 3x3, a zero one taking its default, right made perpendicular to forward, both defaults' when either vanishes or they are parallel, each quantized as toonFaceParams packs it.
func toonFaceAxes(f ToonFaceShadow, axes math3d.Mat4) (forward, right math3d.Vec3) {
	fw, rt := f.Forward, f.Right
	if fw == (math3d.Vec3{}) {
		fw = toonFaceDefaultForward
	}
	if rt == (math3d.Vec3{}) {
		rt = toonFaceDefaultRight
	}
	ortho := func(fw, rt math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
		fw, rt = axes.TransformDir(fw), axes.TransformDir(rt)
		fl := fw.Len()
		if !(fl > 1e-6) || math.IsInf(float64(fl), 0) {
			return fw, rt, false
		}
		fw = fw.Scale(1 / fl)
		rt = rt.Sub(fw.Scale(rt.Dot(fw)))
		rl := rt.Len()
		if !(rl > 1e-4*fl) || math.IsInf(float64(rl), 0) {
			return fw, rt, false
		}
		return fw, rt.Scale(1 / rl), true
	}
	fw, rt, ok := ortho(fw, rt)
	if !ok {
		if fw, rt, ok = ortho(toonFaceDefaultForward, toonFaceDefaultRight); !ok {
			fw, rt = toonFaceDefaultForward, toonFaceDefaultRight
		}
	}
	return octDecode24(octEncode24(fw)), octDecode24(octEncode24(rt))
}

// toonFaceParams returns the three floats the toon shader reads at drawToonFaceOffsets for a part with material m whose face shadow axes are in the space of axes: the packed forward and right (octEncode24 of toonFaceAxes) and, as an integer-valued float, 1 in bit 0 and toonFaceSmoothness times 2 as an 11-bit unorm in bits 1-11. All three are 0 when m has no face shadow map Renderer draws (toonFaceMap), so the shader shades with N·L.
func toonFaceParams(m *Material, axes math3d.Mat4) [3]float32 {
	if toonFaceMap(m) == nil {
		return [3]float32{}
	}
	f := m.Toon.FaceShadow
	fw, rt := toonFaceAxes(f, axes)
	bits := 1 | uint32(math.Round(float64(toonFaceSmoothness(f))*2*2047))<<1
	return [3]float32{octEncode24(fw), octEncode24(rt), float32(bits)}
}

// toonFaceLit returns the share, in [0, 1], of a light arriving along unit direction l that a face-shadowed surface with face shadow f and world head axes forward and right (toonFaceAxes) receives, as the toon shader's sm_toon_face computes it: a is the light's angle around the head's up axis, from 0 at forward to 1 straight behind (0 when the light lies along that axis), mapRight the map's red channel at the surface's UV and mapLeft at its UV mirrored in U, read for a light on the right and on the left side; the surface is lit where the map exceeds a, softened by f's smoothness on each side.
func toonFaceLit(f ToonFaceShadow, forward, right, l math3d.Vec3, mapRight, mapLeft float32) float32 {
	lf, lr := l.Dot(forward), l.Dot(right)
	var a float32
	if h := float32(math.Hypot(float64(lf), float64(lr))); h > 1e-4 {
		a = float32(math.Acos(float64(min(max(lf/h, -1), 1))) / math.Pi)
	}
	t := mapRight
	if lr < 0 {
		t = mapLeft
	}
	smooth := toonFaceSmoothness(f)
	if smooth <= 1e-5 {
		if t > a {
			return 1
		}
		return 0
	}
	return smoothstep32(a-smooth, a+smooth, t)
}

// encodePartDrawUniform encodes the draw uniform of a part drawn through drawResolved: encodeDrawUniform's, with toonDrawParams in visibility.w, toonExtParams in ext_params, toonSpecularParams in normal_matrix's fourth column and toonFaceParams at drawToonFaceOffsets when the part draws with cel shading, the specular only when it has a specular color, so that column stays as PBRDrawUniform.Encode wrote it otherwise, and then, when dst holds sceneToonDrawUniformSize bytes, toonDrawExt after them, returning all sceneToonDrawUniformSize bytes. faceNode is the node whose axes the face shadow's Forward and Right are in (toonFaceNode); nil takes u.Model's.
func encodePartDrawUniform(u *render3d.PBRDrawUniform, m *Material, faceNode *scene3d.Node, dst []byte) []byte {
	out := encodeDrawUniform(u, m, dst)
	if len(dst) >= sceneToonDrawUniformSize {
		out = dst[:sceneToonDrawUniformSize]
		rim, ext := toonDrawExt(m)
		for i := range 4 {
			binary.LittleEndian.PutUint32(out[sceneDrawUniformSize+4*i:], math.Float32bits(rim[i]))
			binary.LittleEndian.PutUint32(out[sceneDrawUniformSize+16+4*i:], math.Float32bits(ext[i]))
		}
	}
	if drawsToon(m) {
		binary.LittleEndian.PutUint32(out[drawOcclusionStrengthOffset:], toonDrawParams(m.Toon))
		for i, v := range toonExtParams(m.Toon) {
			binary.LittleEndian.PutUint32(out[drawExtParamsOffset+4*i:], math.Float32bits(v))
		}
		if spec := toonSpecularParams(m.Toon); spec[0]+spec[1]+spec[2] > 0 {
			for i, v := range spec {
				binary.LittleEndian.PutUint32(out[drawToonSpecularOffset+4*i:], math.Float32bits(v))
			}
		}
		axes := u.Model
		if faceNode != nil && toonFaceMap(m) != nil {
			axes = faceNode.WorldMatrix()
		}
		for i, v := range toonFaceParams(m, axes) {
			binary.LittleEndian.PutUint32(out[drawToonFaceOffsets[i]:], math.Float32bits(v))
		}
	}
	return out
}

// toonBand returns the share, in [0, 1], of a light that cel shading with t gives a surface at ndl = N·L (unclamped, -1 to 1) with filtered shadow visibility shadowVis, as Renderer's toon shader computes it: ndl is remapped so the first band edge falls at t's threshold and the last at 1, quantized as render3d.ToonQuantizeBand does with t's smoothness, and capped by the shadow, thresholded at half visibility and softened by the same smoothness (at least 0.1), so partly lit shadow-map texels do not cut stripes into a band. A surface lit at toonBand b receives the light times toonTint.
func toonBand(t ToonShading, ndl, shadowVis float32) float32 {
	bands, threshold := toonEdges(t)
	smooth := toonExtParams(t)[3]
	n := float32(bands)
	c := 1/n + (ndl-threshold)*((n-1)/n)/max(1-threshold, 0.001)
	band := render3d.ToonQuantizeBand(min(max(c, 0), 1), bands, smooth)
	return min(band, toonShadowStep(shadowVis, smooth))
}

// toonTint returns the share of a light's color a cel-shaded surface with t receives at toonBand band, as the toon shader's sm_toon_tint computes it: ShadowColor + (1 - ShadowColor) * band for the key light, the first directional light, and for every light unless t.ShadowColorKeyOnly is set, in which case any other light gives band alone, and so nothing to a surface it does not reach.
func toonTint(t ToonShading, band float32, key bool) math3d.Vec3 {
	if t.ShadowColorKeyOnly && !key {
		return math3d.Vec3{X: band, Y: band, Z: band}
	}
	s := toonExtParams(t)
	return math3d.Vec3{X: s[0] + (1-s[0])*band, Y: s[1] + (1-s[1])*band, Z: s[2] + (1-s[2])*band}
}

// toonSpecular returns the share, in [0, 1], of a light's color times t.Specular that Renderer's toon shader adds at a surface with unit normal n, unit direction to the light l, unit direction to the eye v, unit strand axis axis (the part's local Y axis in world space) and filtered shadow visibility shadowVis. It is 0 where N·L is not positive; otherwise x is N·H, H the half vector, or with SpecularStrands the sine of the angle between H and the axis projected onto the surface (a Kajiya-Kay strand term), and pow(x, 32) is stepped at 1 - size, softened by the smoothness, as render3d.EvaluateToon steps its specular, then capped by the shadow as toonBand caps a band.
func toonSpecular(t ToonShading, n, l, v, axis math3d.Vec3, shadowVis float32) float32 {
	if n.Dot(l) <= 0 {
		return 0
	}
	hs := l.Add(v)
	hl := hs.Len()
	if hl <= 1e-5 {
		return 0
	}
	h := hs.Scale(1 / hl)
	size, smooth, strands := toonSpecularShape(t)
	x := n.Dot(h)
	if strands {
		tan := axis.Sub(n.Scale(n.Dot(axis)))
		tl := tan.Len()
		if tl <= 1e-4 {
			return 0
		}
		th := tan.Scale(1 / tl).Dot(h)
		x = float32(math.Sqrt(float64(max(1-th*th, 0))))
	}
	if x <= 0 {
		return 0
	}
	raw := float32(math.Pow(float64(x), 32))
	thr := 1 - size
	var s float32
	if smooth <= 1e-5 {
		if raw >= thr {
			s = 1
		}
	} else {
		s = smoothstep32(thr-smooth, thr+smooth, raw)
	}
	return s * toonShadowStep(shadowVis, toonExtParams(t)[3])
}

// smoothstep32 is WGSL's smoothstep with its divisor kept from 0, as sm_toon_smoothstep computes it.
func smoothstep32(e0, e1, x float32) float32 {
	u := min(max((x-e0)/max(e1-e0, 0.00001), 0), 1)
	return u * u * (3 - 2*u)
}

// toonShadowStep returns the share of a light a cel-shaded surface keeps at filtered shadow visibility vis with band smoothness smooth: a smoothstep across half visibility, 0.1 + 0.8 * smooth wide on each side.
func toonShadowStep(vis, smooth float32) float32 {
	w := 0.1 + 0.8*smooth
	x := min(max((min(max(vis, 0), 1)-(0.5-w))/(2*w), 0), 1)
	return x * x * (3 - 2*x)
}

// toonLightingWGSL bands each directional, point and spot light as toonBand does, from its unclamped N·L and its filtered shadow visibility, tints each light as toonTint does, the first directional light being the key light, adds the specular toonSpecular computes times the light, and adds the ambient light unbanded.
const toonLightingWGSL = `
struct SmToonParams {
	bands: f32,
	threshold: f32,
	smoothness: f32,
	shadow: vec3<f32>,
	key_only: bool,
	spec: vec3<f32>,
	spec_size: f32,
	spec_smooth: f32,
	spec_strands: f32,
	view: vec3<f32>,
	axis: vec3<f32>,
	face_on: bool,
	face_forward: vec3<f32>,
	face_right: vec3<f32>,
	face_smooth: f32,
	face_map_right: f32,
	face_map_left: f32,
	shade_direct_on: bool,
	shade_direct: vec3<f32>,
	ramp_on: bool,
	ramp_full: bool,
}

// sm_toon_oct_decode matches octDecode24.
fn sm_toon_oct_decode(bits: f32) -> vec3<f32> {
	let b = u32(bits);
	let e = vec2<f32>(f32(b & 4095u), f32(b >> 12u)) / 4095.0 * 2.0 - vec2<f32>(1.0, 1.0);
	var v = vec3<f32>(e.x, e.y, 1.0 - abs(e.x) - abs(e.y));
	if (v.z < 0.0) {
		v = vec3<f32>((1.0 - abs(e.y)) * select(1.0, -1.0, e.x < 0.0), (1.0 - abs(e.x)) * select(1.0, -1.0, e.y < 0.0), v.z);
	}
	return normalize(v);
}

fn sm_toon_smoothstep(edge0: f32, edge1: f32, x: f32) -> f32 {
	let t = clamp((x - edge0) / max(edge1 - edge0, 0.00001), 0.0, 1.0);
	return t * t * (3.0 - 2.0 * t);
}

// sm_toon_quantize_band matches render3d.ToonQuantizeBand.
fn sm_toon_quantize_band(ndl: f32, bands: f32, smoothness: f32) -> f32 {
	let c = clamp(ndl, 0.0, 1.0);
	let n = max(bands, 2.0);
	let x = c * n;
	if (smoothness <= 0.00001) {
		return min(floor(x), n - 1.0) / (n - 1.0);
	}
	let w = min(smoothness, 0.5);
	let k = clamp(floor(x + 0.5), 1.0, n - 1.0);
	return (k - 1.0 + sm_toon_smoothstep(k - w, k + w, x)) / (n - 1.0);
}

// sm_toon_shadow matches toonShadowStep.
fn sm_toon_shadow(vis: f32, p: SmToonParams) -> f32 {
	let w = 0.1 + 0.8 * p.smoothness;
	return sm_toon_smoothstep(0.5 - w, 0.5 + w, clamp(vis, 0.0, 1.0));
}

// sm_toon_band matches toonBand: the band of the remapped N·L, capped by the shadow thresholded at half visibility, so a partly lit shadow-map texel never cuts a stripe into a band.
fn sm_toon_band(ndl: f32, vis: f32, p: SmToonParams) -> f32 {
	let n = max(p.bands, 2.0);
	let c = 1.0 / n + (ndl - p.threshold) * ((n - 1.0) / n) / max(1.0 - p.threshold, 0.001);
	let band = sm_toon_quantize_band(clamp(c, 0.0, 1.0), n, p.smoothness);
	return min(band, sm_toon_shadow(vis, p));
}

// sm_toon_face matches toonFaceLit: the share of a light arriving along l a face-shadowed surface receives, from the light's angle around the head's up axis and the threshold map read for the light's side.
fn sm_toon_face(l: vec3<f32>, p: SmToonParams) -> f32 {
	let lf = dot(l, p.face_forward);
	let lr = dot(l, p.face_right);
	let h = sqrt(lf * lf + lr * lr);
	var a: f32 = 0.0;
	if (h > 0.0001) {
		a = acos(clamp(lf / h, -1.0, 1.0)) * 0.31830989;
	}
	var t = p.face_map_right;
	if (lr < 0.0) {
		t = p.face_map_left;
	}
	if (p.face_smooth <= 0.00001) {
		return select(0.0, 1.0, t > a);
	}
	return sm_toon_smoothstep(a - p.face_smooth, a + p.face_smooth, t);
}

// sm_toon_tint matches toonTint: the share of a light's color a surface at band receives, key being true for the key light.
fn sm_toon_tint(band: f32, p: SmToonParams, key: bool) -> vec3<f32> {
	if (p.key_only && !key) {
		return vec3<f32>(band, band, band);
	}
	return mix(p.shadow, vec3<f32>(1.0, 1.0, 1.0), band);
}

// sm_toon_specular matches toonSpecular.
fn sm_toon_specular(n: vec3<f32>, l: vec3<f32>, vis: f32, p: SmToonParams) -> f32 {
	if (dot(n, l) <= 0.0) {
		return 0.0;
	}
	let hs = l + p.view;
	let hl = length(hs);
	if (hl <= 0.00001) {
		return 0.0;
	}
	let h = hs / hl;
	var x = dot(n, h);
	if (p.spec_strands > 0.5) {
		let t = p.axis - n * dot(n, p.axis);
		let tl = length(t);
		if (tl <= 0.0001) {
			return 0.0;
		}
		let th = dot(t / tl, h);
		x = sqrt(max(1.0 - th * th, 0.0));
	}
	if (x <= 0.0) {
		return 0.0;
	}
	let raw = pow(x, 32.0);
	let thr = 1.0 - p.spec_size;
	var s: f32 = 0.0;
	if (p.spec_smooth <= 0.00001) {
		if (raw >= thr) {
			s = 1.0;
		}
	} else {
		s = sm_toon_smoothstep(thr - p.spec_smooth, thr + p.spec_smooth, raw);
	}
	return s * sm_toon_shadow(vis, p);
}

// sm_toon_rim is the cel rim toonRim computes at a surface with unit normal n seen along unit view direction view_dir, for rim strength strength: toon_rim's color times the step of 1 - N·V across toon_rim.w's edge, softened by toon_ext.x on each side and hard when that is 0.
fn sm_toon_rim(n: vec3<f32>, view_dir: vec3<f32>, strength: f32) -> vec3<f32> {
	let x = 1.0 - clamp(dot(n, view_dir), 0.0, 1.0);
	let edge = pbr_draw.toon_rim.w;
	let soft = pbr_draw.toon_ext.x;
	var rim = select(0.0, 1.0, x >= edge);
	if (soft > 0.00001) {
		rim = sm_toon_smoothstep(edge - soft, edge + soft, x);
	}
	return pbr_draw.toon_rim.rgb * (strength * rim);
}

// sm_toon_ramp reads a toon part's ramp, bound in its metallic-roughness slot (toonRampMap), at u along its middle row.
fn sm_toon_ramp(u: f32) -> vec3<f32> {
	return textureSampleLevel(mr_tex, mr_samp, vec2<f32>(clamp(u, 0.0, 1.0), 0.5), 0.0).rgb;
}

// sm_toon_light is the light of color radiance, arriving along unit direction l with shadow visibility vis, that a toon surface with unit normal n and base color base_color reflects, key being true for the key light: its banded diffuse share, from the face shadow map instead of N·L when the part has one, tinted by the ramp's color at that share or at N·L times the cast shadow's share (toonRampCoord) when the part has a ramp, else by MToon's shade color when it has one, else as toonTint does, and, when the part has one, its cel specular.
fn sm_toon_light(n: vec3<f32>, l: vec3<f32>, radiance: vec3<f32>, vis: f32, base_color: vec3<f32>, p: SmToonParams, key: bool) -> vec3<f32> {
	var band: f32;
	if (p.face_on) {
		band = min(sm_toon_face(l, p), sm_toon_shadow(vis, p));
	} else if (p.ramp_on) {
		// toonRampCoord.
		let ndl = dot(n, l);
		band = clamp(select(ndl, ndl * 0.5 + 0.5, p.ramp_full), 0.0, 1.0) * sm_toon_shadow(vis, p);
	} else {
		band = sm_toon_band(dot(n, l), vis, p);
	}
	var c: vec3<f32>;
	if (p.ramp_on) {
		c = base_color * (radiance * sm_toon_ramp(band));
	} else if (p.shade_direct_on && (!p.key_only || key)) {
		c = mix(p.shade_direct, base_color, band) * radiance;
	} else {
		c = base_color * (radiance * sm_toon_tint(band, p, key));
	}
	if (p.spec.r + p.spec.g + p.spec.b > 0.0) {
		c = c + p.spec * radiance * sm_toon_specular(n, l, vis, p);
	}
	return c;
}

// Area lights (dir_kind.w = 2) are banded as one-sided point lights at their center.
fn sm_toon_cluster_light_radiance(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, base_color: vec3<f32>, p: SmToonParams, draw_layer: u32, point_vis: vec4<f32>, spot_vis: vec4<f32>) -> vec3<f32> {
	if (!light_mask_matches(light.mask_pad.x, draw_layer)) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let intensity = light.color_intensity.w;
	if (light.pos_range.w <= 0.0 || intensity <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	if (light.dir_kind.w > 1.5) {
		let area_shape = light.mask_pad.w & 7u;
		let area_two_sided = (light.mask_pad.w & 8u) != 0u;
		if (area_shape <= 1u && !area_two_sided && dot(world_pos - light.pos_range.xyz, light.dir_kind.xyz) <= 0.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
	}
	let to_light = light.pos_range.xyz - world_pos;
	let dist_sq = dot(to_light, to_light);
	if (dist_sq <= 1e-12) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let l = to_light / sqrt(dist_sq);
	var atten = point_light_attenuation(dist_sq, light.pos_range.w);
	var svis: f32 = 1.0;
	var cookie = vec3<f32>(1.0, 1.0, 1.0);
	if (light.dir_kind.w > 0.5 && light.dir_kind.w <= 1.5) {
		atten = atten * spot_cone_attenuation(light.dir_kind.xyz, l, light.spot_params.x, light.spot_params.y);
		if (light.mask_pad.y > 0u && light.mask_pad.y <= 4u) {
			svis = spot_vis_for_tile(spot_vis, i32(light.mask_pad.y - 1u));
		}
		if (atten > 0.0) {
			cookie = sample_spot_cookie(world_pos, light.cookie_view_proj, light.cookie_uv_rect);
		}
	} else if (light.dir_kind.w <= 0.5) {
		if (light.mask_pad.y > 0u && light.mask_pad.y <= 4u) {
			svis = point_vis_for_tile(point_vis, i32(light.mask_pad.y - 1u));
		}
		if (atten > 0.0 && light.cookie_uv_rect.z > 0.0) {
			cookie = sample_point_cookie(-l, light.cookie_view_proj[0], light.cookie_uv_rect);
		}
	}
	if (light.dir_kind.w > 1.5) {
		svis = cluster_light_shadow_vis(light, spot_vis);
	}
	if (atten <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	return sm_toon_light(n, l, light.color_intensity.rgb * cookie * intensity * atten, svis, base_color, p, false);
}

fn shade_toon_layered(world_pos: vec3<f32>, normal: vec3<f32>, base_color: vec3<f32>, p: SmToonParams, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	let n = normalize(normal);
	var lo = (lights.ambient.xyz + hemisphere_fill(n)) * base_color * ao;
	let dir_count = lights.counts.x;
	for (var di: u32 = 0u; di < 4u; di = di + 1u) {
		if (di >= dir_count) {
			break;
		}
		if (!light_mask_matches(light_mask_u32(lights.dir_masks, di), draw_layer)) {
			continue;
		}
		let dl = lights.directional[di];
		var vis: f32 = 1.0;
		var rad = dl.color.xyz;
		if (di == 0u) {
			vis = max(shadow_vis.r, max(shadow_vis.g, shadow_vis.b));
			if (vis > 1e-4) {
				rad = rad * (shadow_vis / vis);
			}
		}
		lo = lo + sm_toon_light(n, dl.to_light.xyz, rad, vis, base_color, p, di == 0u);
	}
	let pt_count = lights.counts.y;
	for (var pi_idx: u32 = 0u; pi_idx < 16u; pi_idx = pi_idx + 1u) {
		if (pi_idx >= pt_count) {
			break;
		}
		if (!light_mask_matches(light_mask_u32(lights.point_masks[pi_idx / 4u], pi_idx % 4u), draw_layer)) {
			continue;
		}
		let pl = lights.point[pi_idx];
		let to_light = pl.position_range.xyz - world_pos;
		let dist_sq = dot(to_light, to_light);
		let atten = point_light_attenuation(dist_sq, pl.position_range.w);
		if (atten > 0.0 && dist_sq > 1e-12) {
			let l = to_light / sqrt(dist_sq);
			let pvis = point_vis_for_tile(point_vis, point_shadow_tile_for_slot(pi_idx));
			var rad = pl.color.xyz * atten;
			if (lights.point_cookie_uv[pi_idx].z > 0.0) {
				rad = pl.color.xyz * sample_point_cookie(-l, lights.point_cookie_inv_rot[pi_idx], lights.point_cookie_uv[pi_idx]) * atten;
			}
			lo = lo + sm_toon_light(n, l, rad, pvis, base_color, p, false);
		}
	}
	let spot_count = lights.counts.z;
	for (var si: u32 = 0u; si < 8u; si = si + 1u) {
		if (si >= spot_count) {
			break;
		}
		if (!light_mask_matches(light_mask_u32(lights.spot_masks[si / 4u], si % 4u), draw_layer)) {
			continue;
		}
		let sl = lights.spot[si];
		let to_light = sl.position_range.xyz - world_pos;
		let dist_sq = dot(to_light, to_light);
		if (dist_sq > 1e-12) {
			let l = to_light / sqrt(dist_sq);
			let atten = point_light_attenuation(dist_sq, sl.position_range.w) * spot_cone_attenuation(sl.direction_scale.xyz, l, sl.direction_scale.w, sl.color_offset.w);
			if (atten > 0.0) {
				let svis = spot_vis_for_tile(spot_vis, spot_shadow_tile_for_slot(si));
				let cookie = sample_spot_cookie(world_pos, lights.spot_cookie_vp[si], lights.spot_cookie_uv[si]);
				lo = lo + sm_toon_light(n, l, sl.color_offset.xyz * cookie * atten, svis, base_color, p, false);
			}
		}
	}
	return lo;
}
`

// toonClusteredStorageWGSL adds the clustered local lights of the fragment's cell, read from the storage buffers.
const toonClusteredStorageWGSL = `
fn shade_toon_clustered_layered(world_pos: vec3<f32>, normal: vec3<f32>, base_color: vec3<f32>, p: SmToonParams, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	var lo = shade_toon_layered(world_pos, normal, base_color, p, shadow_vis, point_vis, spot_vis, draw_layer, ao);
	let tiles_x = cluster_params.grid_info.x;
	let tiles_y = cluster_params.grid_info.y;
	if (tiles_x == 0u || tiles_y == 0u) {
		return lo;
	}
	let n = normalize(normal);
	let vp_w = max(cluster_params.viewport_depth.x, 1.0);
	let vp_h = max(cluster_params.viewport_depth.y, 1.0);
	let tx = min(u32(max(frag_pos.x, 0.0) / vp_w * f32(tiles_x)), tiles_x - 1u);
	let ty = min(u32(max(frag_pos.y, 0.0) / vp_h * f32(tiles_y)), tiles_y - 1u);
	let view_pos = camera.view * vec4<f32>(world_pos, 1.0);
	let slice_z = cluster_find_slice(-view_pos.z);
	let cell = cluster_cells[(slice_z * tiles_y + ty) * tiles_x + tx];
	for (var i: u32 = 0u; i < cell.y; i = i + 1u) {
		lo = lo + sm_toon_cluster_light_radiance(cluster_lights[cluster_indices[cell.x + i]], world_pos, n, base_color, p, draw_layer, point_vis, spot_vis);
	}
	return lo;
}
`

// toonClusteredFallbackWGSL adds the local lights of the uniform-buffer fallback.
const toonClusteredFallbackWGSL = `
fn shade_toon_clustered_layered(world_pos: vec3<f32>, normal: vec3<f32>, base_color: vec3<f32>, p: SmToonParams, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, frag_pos: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	var lo = shade_toon_layered(world_pos, normal, base_color, p, shadow_vis, point_vis, spot_vis, draw_layer, ao);
	let n = normalize(normal);
	let count = min(fallback_lights.info.x, 16u);
	for (var i: u32 = 0u; i < count; i = i + 1u) {
		lo = lo + sm_toon_cluster_light_radiance(fallback_lights.local[i], world_pos, n, base_color, p, draw_layer, point_vis, spot_vis);
	}
	return lo;
}
`

// toonFragmentBodyWGSL opens the toon fragment stage: litFragmentBodyWGSL's discards, normal and shadow lookups, then banded or ramped direct light with its cel specular, unbanded light-probe SH irradiance without specular IBL, the colored Fresnel rim toonRim computes and emissive, ending in fog like litFragmentBodyWGSL so the lit or linear tail closes it.
const toonFragmentBodyWGSL = `
@fragment
fn fs_main(in: VertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample in uniform control flow, before any cutout or alpha-hash discard.
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);
	// A toon part's occlusion slot holds its face shadow map (toonFaceMap), read at the UV and at the UV mirrored in U for a light on the head's right and left.
	let face_map_right = textureSample(occlusion_tex, occlusion_samp, in.uv).r;
	let face_map_left = textureSample(occlusion_tex, occlusion_samp, vec2<f32>(1.0 - in.uv.x, in.uv.y)).r;
	let base = pbr_draw.base_color * texel;
	if (pbr_draw.pbr_params.z > 0.0 && base.a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	var n = normalize(in.world_normal);
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
	}
	let view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
	var dir_vis = vec3<f32>(1.0, 1.0, 1.0);
	var pt_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if ((pbr_draw.visibility.y & 262144u) == 0u) {
		if (scene_env.params.z > 0.5) {
			let dv = scene_dir_shadow(in.world_pos, n);
			dir_vis = vec3<f32>(dv, dv, dv);
		}
		if (scene_env.params.w > 0.5) {
			pt_vis = sample_point_shadow_atlas(in.world_pos, n);
		}
		if (scene_env.extra.x > 0.5) {
			spot_vis = sample_spot_shadow_atlas(in.world_pos, n);
		}
	}
	// visibility.w holds toonDrawParams: the band count minus 1 in its low 3 bits, ShadowColorKeyOnly in bit 3, the rim strength as a 12-bit unorm in bits 4-15 and the first band edge's N·L, mapped from [-1, 1], as a 16-bit unorm in its high 16 bits; ext_params holds toonExtParams: the shadow color and the smoothness.
	var toon: SmToonParams;
	toon.bands = f32((pbr_draw.visibility.w & 7u) + 1u);
	toon.key_only = (pbr_draw.visibility.w & 8u) != 0u;
	toon.threshold = f32(pbr_draw.visibility.w >> 16u) / 65535.0 * 2.0 - 1.0;
	toon.smoothness = pbr_draw.ext_params.w;
	toon.shadow = pbr_draw.ext_params.xyz;
	// normal_matrix[3] holds toonSpecularParams: the specular color, and the size, smoothness and strand mode packed into an integer-valued w.
	let spec = pbr_draw.normal_matrix[3];
	let spec_bits = u32(spec.w);
	toon.spec = spec.xyz;
	toon.spec_size = f32(spec_bits & 4095u) / 4095.0;
	toon.spec_smooth = f32((spec_bits >> 12u) & 2047u) / 4094.0;
	toon.spec_strands = f32(spec_bits >> 23u);
	toon.view = view_dir;
	toon.axis = pbr_draw.model[1].xyz / max(length(pbr_draw.model[1].xyz), 0.000001);
	// The w of normal_matrix's first three columns holds toonFaceParams: the head's forward and right, octahedral-packed, and the face shadow flag and smoothness.
	let face_bits = u32(pbr_draw.normal_matrix[2].w);
	toon.face_on = (face_bits & 1u) != 0u;
	toon.face_forward = sm_toon_oct_decode(pbr_draw.normal_matrix[0].w);
	toon.face_right = sm_toon_oct_decode(pbr_draw.normal_matrix[1].w);
	toon.face_smooth = f32((face_bits >> 1u) & 2047u) / 4094.0;
	toon.face_map_right = face_map_right;
	toon.face_map_left = face_map_left;
	toon.shade_direct_on = false;
	toon.shade_direct = vec3<f32>(0.0, 0.0, 0.0);
	// toon_rim and toon_ext hold toonDrawExt: the rim color and edge, the rim softness, and 1 for a ramp or 2 for one over the full N·L range.
	toon.ramp_on = pbr_draw.toon_ext.y > 0.5;
	toon.ramp_full = pbr_draw.toon_ext.y > 1.5;
	let rim_strength = f32((pbr_draw.visibility.w >> 4u) & 4095u) / 4095.0;
	let ssao = textureSampleLevel(ssao_tex, ssao_samp, in.clip.xy * scene_env.viewport.xy, 0.0).r;
	var lit = shade_toon_clustered_layered(in.world_pos, n, base.rgb, toon, dir_vis, pt_vis, spot_vis, in.clip, pbr_draw.visibility.x, ssao);
	if (probe_ibl.params.x > 0.0) {
		lit = lit + base.rgb * (evaluate_probe_irradiance_sh(n) * (0.31830989 * probe_ibl.params.x * ssao));
	}
	if (rim_strength > 0.0) {
		lit = lit + sm_toon_rim(n, view_dir, rim_strength);
	}
	lit = lit + pbr_draw.emissive.rgb * emissive_texel.rgb;
	let fogged = select(apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog), lit, (pbr_draw.visibility.y & 524288u) != 0u);
`

// toonShaderWGSL returns the toon scene shader for the clustered storage or uniform-buffer fallback lights, tone mapped or linear, with or without vertex colors, its PBRDrawUniform extended by toonDrawUniformTailWGSL.
func toonShaderWGSL(fallback, linear, colored bool) string {
	clustered, tail := toonClusteredStorageWGSL, litFragmentTailWGSL
	if fallback {
		clustered = toonClusteredFallbackWGSL
	}
	if linear {
		tail = linearFragmentTailWGSL
	}
	return toonShaderPreludeWGSL(fallback, colored) + toonLightingWGSL + clustered + coloredBaseExpr(toonFragmentBodyWGSL, colored) + tail
}

// toonShaderPreludeWGSL is shaderPreludeWGSL with its PBRDrawUniform extended by toonDrawUniformTailWGSL, for the toon and extended MToon shaders.
func toonShaderPreludeWGSL(fallback, colored bool) string {
	return strings.Replace(shaderPreludeWGSL(fallback, colored), pbrDrawUniformTailWGSL, toonDrawUniformTailWGSL, 1)
}

// toonPipeIndex returns the index of the colored or uncolored toon pipeline set in r.toonPipes.
func toonPipeIndex(colored bool) int {
	if colored {
		return 1
	}
	return 0
}

// createToonPipelineGroup creates the cel-shading pipelines of the lit pipeline IDs of pipeline group g, with or without vertex colors, at their litPipeIndex in r.toonPipes.
func (r *Renderer) createToonPipelineGroup(g int, colored bool) error {
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	mod, err := r.litShaderModule(toonShaderWGSL(fallback, opts.LinearOutput, colored))
	if err != nil {
		return fmt.Errorf("scenemodel: compile toon shader: %w", err)
	}
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = r.texLayout
	base, frontFace := g<<3, gpu.FrontCCW
	if base&mirroredPipeline != 0 {
		frontFace = gpu.FrontCW
	}
	vertexLayout, suffix := render3d.MeshVertexLayout(), ".toon"
	if colored {
		vertexLayout, suffix = render3d.ColoredVertexLayout(), ".colored.toon"
	}
	c := toonPipeIndex(colored)
	for id := base; id < base+8; id++ {
		if id&unlitPipeline != 0 {
			continue
		}
		cull, depth := pipelineState(id, depthFormat)
		target := gpu.ColorTargetState{Format: r.colorFormatFor(ShadingLit), WriteMask: gpu.ColorWriteAll}
		if id&2 != 0 {
			target.Blend = gpu.BlendAlpha()
		}
		pipe, err := r.createPartPipeline(gpu.PipelineDesc{
			Label:         fmt.Sprintf("%s.pipeline.%d%s", label, id, suffix),
			Layouts:       layouts,
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
			DepthStencil:  depth,
			Targets:       []gpu.ColorTargetState{target},
			SampleCount:   r.sampleCountFor(ShadingLit),
			Retained:      opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: toon pipeline %d: %w", id, err)
		}
		r.toonPipes[c][litPipeIndex(uint32(id))] = pipe
	}
	return nil
}

// ensureToonPipelineGroups creates the cel-shading pipelines of every pipeline group with its bit set in groups, with or without vertex colors, that are not made yet. A group that fails is left unmade and the error returned.
func (r *Renderer) ensureToonPipelineGroups(groups uint16, colored bool) error {
	c := toonPipeIndex(colored)
	for g := 0; g < pipelineIDs>>3; g++ {
		if groups&(1<<g) == 0 || r.toonPipes[c][g<<2] != nil {
			continue
		}
		if err := r.createToonPipelineGroup(g, colored); err != nil {
			for id := g << 2; id < g<<2+4; id++ {
				if p := r.toonPipes[c][id]; p != nil {
					_ = p.Close()
					r.toonPipes[c][id] = nil
				}
			}
			return err
		}
	}
	return nil
}

// ensureToonPipelines creates the cel-shading pipelines of r.toonPipeGroups that are not made yet.
func (r *Renderer) ensureToonPipelines() error {
	if err := r.ensureToonPipelineGroups(r.toonPipeGroups[0], false); err != nil {
		return err
	}
	return r.ensureToonPipelineGroups(r.toonPipeGroups[1], true)
}

// --- Extended MToon 1.0 shader and per-part GPU map array (VRMC_materials_mtoon) ---

const (
	mtoonTexShade = iota
	mtoonTexShift
	mtoonTexMatcap
	mtoonTexRim
	mtoonTexUVMask
	mtoonTexCount
)

const mtoonUniformSize = 7 * 16 // 112 bytes

type mtoonTexKey [mtoonTexCount]*Texture

type sharedMToonMaps struct {
	key     mtoonTexKey
	tex     *gpu.Texture
	sampler *sharedSampler
	layers  [mtoonTexCount]float32
	bytes   uint64
	refs    int
}

type mtoonPartGPU struct {
	matSlot  uint32
	mat      *sharedMaterial
	matGroup *gpu.BindGroup
	texKey   mtoonTexKey
	uniform  *gpu.Buffer
	maps     *sharedMToonMaps
	group    *gpu.BindGroup
}

// drawsMToonExtended reports whether m needs the extended MToon pipeline
// (shadeColor/shadeMultiplyTexture, shadingShiftTexture, matcapTexture,
// rimMultiplyTexture, colored parametric rim, rimLightingMix, GI equalization,
// or UV animation).
func drawsMToonExtended(m *Material) bool {
	if !drawsToon(m) {
		return false
	}
	t := &m.Toon
	return t.ShadeMultiplyTexture != nil ||
		t.ShadeColor != (math3d.Vec3{}) ||
		t.ShadingShiftTexture != nil ||
		t.MatcapTexture != nil ||
		t.RimMultiplyTexture != nil ||
		t.UVAnimationMaskTexture != nil ||
		t.UVAnimationScrollX != 0 ||
		t.UVAnimationScrollY != 0 ||
		t.UVAnimationRotation != 0 ||
		t.GIEqualization > 0 ||
		t.RimLightingMix > 0 ||
		t.RimColor != (math3d.Vec3{})
}

func mtoonTextures(t *ToonShading) mtoonTexKey {
	return mtoonTexKey{
		mtoonTexShade:  t.ShadeMultiplyTexture,
		mtoonTexShift:  t.ShadingShiftTexture,
		mtoonTexMatcap: t.MatcapTexture,
		mtoonTexRim:    t.RimMultiplyTexture,
		mtoonTexUVMask: t.UVAnimationMaskTexture,
	}
}

func encodeMToonUniform(m *Material, layers [mtoonTexCount]float32, dst []byte) []byte {
	if cap(dst) < mtoonUniformSize {
		dst = make([]byte, mtoonUniformSize)
	} else {
		dst = dst[:mtoonUniformSize]
	}
	t := &m.Toon
	hasShadeDirect := float32(0)
	if t.ShadeMultiplyTexture != nil || t.ShadeColor != (math3d.Vec3{}) {
		hasShadeDirect = 1
	}
	hasRimColor := float32(0)
	if t.RimColor != (math3d.Vec3{}) || t.RimMultiplyTexture != nil {
		hasRimColor = 1
	}
	rimColor := t.RimColor
	if rimColor == (math3d.Vec3{}) && t.Rim > 0 {
		rimColor = math3d.Vec3{X: t.Rim, Y: t.Rim, Z: t.Rim}
	}
	rimPower := t.RimFresnelPower
	if rimPower <= 0 && t.RimMultiplyTexture != nil && t.RimColor == (math3d.Vec3{}) {
		rimPower = 5
	}
	hasMatcap := float32(0)
	if t.MatcapTexture != nil {
		hasMatcap = 1
	}
	vals := [28]float32{
		// shade_color
		max(t.ShadeColor.X, 0), max(t.ShadeColor.Y, 0), max(t.ShadeColor.Z, 0), hasShadeDirect,
		// matcap_gi
		max(t.MatcapFactor.X, 0), max(t.MatcapFactor.Y, 0), max(t.MatcapFactor.Z, 0), toonUnit(t.GIEqualization),
		// rim_params
		max(rimColor.X, 0), max(rimColor.Y, 0), max(rimColor.Z, 0), max(rimPower, 0),
		// shift_rimlift
		t.ShadingShiftTextureScale, t.RimLift, hasRimColor, hasMatcap,
		// uv_anim
		t.UVAnimationScrollX, t.UVAnimationScrollY, t.UVAnimationRotation, t.UVAnimationTime,
		// layers: shade, shift, matcap, rim (each layer+1, 0 when absent)
		layers[mtoonTexShade], layers[mtoonTexShift], layers[mtoonTexMatcap], layers[mtoonTexRim],
		// layers2: x=uv_mask (layer+1, 0 when absent), y=rim_lighting_mix in [0, 1]
		layers[mtoonTexUVMask], toonUnit(t.RimLightingMix), 0, 0,
	}
	for i, v := range vals {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			v = 0
		}
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
	}
	return dst
}

const mtoonExtWGSL = `
struct SmMToonUniform {
	shade_color: vec4<f32>,
	matcap_gi: vec4<f32>,
	rim_params: vec4<f32>,
	shift_rimlift: vec4<f32>,
	uv_anim: vec4<f32>,
	layers: vec4<f32>,
	layers2: vec4<f32>,
}

@group(3) @binding(8) var<uniform> mtoon: SmMToonUniform;
@group(3) @binding(9) var mtoon_maps_tex: texture_2d_array<f32>;
@group(3) @binding(10) var mtoon_maps_samp: sampler;

fn sm_mtoon_srgb_ch(c: f32) -> f32 {
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

fn sm_mtoon_srgb_to_linear(c: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(sm_mtoon_srgb_ch(c.x), sm_mtoon_srgb_ch(c.y), sm_mtoon_srgb_ch(c.z));
}

fn sm_mtoon_sample_layer(layer: f32, uv: vec2<f32>, def: vec4<f32>) -> vec4<f32> {
	let idx = max(i32(layer + 0.5) - 1, 0);
	let s = textureSample(mtoon_maps_tex, mtoon_maps_samp, uv, idx);
	return select(def, s, layer > 0.5);
}
`

const mtoonFragmentBodyWGSL = `
@fragment
fn fs_main(in: VertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let uv_mask = sm_mtoon_sample_layer(mtoon.layers2.x, fract(in.uv), vec4<f32>(1.0, 1.0, 1.0, 1.0)).b;
	var anim_uv = in.uv;
	let uv_time = mtoon.uv_anim.w;
	var uv_animated = false;
	if (uv_time != 0.0 && (mtoon.uv_anim.x != 0.0 || mtoon.uv_anim.y != 0.0 || mtoon.uv_anim.z != 0.0)) {
		let t = uv_time * uv_mask;
		let angle = mtoon.uv_anim.z * t;
		if (angle != 0.0) {
			let p = anim_uv - vec2<f32>(0.5, 0.5);
			let ca = cos(angle);
			let sa = sin(angle);
			anim_uv = vec2<f32>(p.x * ca - p.y * sa, p.x * sa + p.y * ca) + vec2<f32>(0.5, 0.5);
		}
		anim_uv = anim_uv + vec2<f32>(mtoon.uv_anim.x * t, mtoon.uv_anim.y * t);
		uv_animated = true;
	}
	let map_uv = select(anim_uv, fract(anim_uv), uv_animated);

	// Sample every texture in uniform control flow before discards.
	let texel = sample_base_color(anim_uv, in.local_pos, in.local_normal);
	let emissive_texel = sample_emissive(anim_uv, in.local_pos, in.local_normal);
	let face_map_right = textureSample(occlusion_tex, occlusion_samp, anim_uv).r;
	let face_map_left = textureSample(occlusion_tex, occlusion_samp, vec2<f32>(1.0 - anim_uv.x, anim_uv.y)).r;
	let shade_raw = sm_mtoon_sample_layer(mtoon.layers.x, map_uv, vec4<f32>(1.0, 1.0, 1.0, 1.0));
	let shift_val = sm_mtoon_sample_layer(mtoon.layers.y, map_uv, vec4<f32>(0.0, 0.0, 0.0, 1.0)).r;
	let rim_raw = sm_mtoon_sample_layer(mtoon.layers.w, map_uv, vec4<f32>(1.0, 1.0, 1.0, 1.0));

	var n = normalize(in.world_normal);
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
	}
	let vn_raw = (camera.view * vec4<f32>(n, 0.0)).xyz;
	let vn_len = length(vn_raw);
	var vn = vec3<f32>(0.0, 0.0, 1.0);
	if (vn_len > 0.00001) {
		vn = vn_raw / vn_len;
	}
	let mc_uv = clamp(vec2<f32>(vn.x * 0.5 + 0.5, 0.5 - vn.y * 0.5), vec2<f32>(0.001, 0.001), vec2<f32>(0.999, 0.999));
	let matcap_raw = sm_mtoon_sample_layer(mtoon.layers.z, mc_uv, vec4<f32>(0.0, 0.0, 0.0, 1.0));

	let base = pbr_draw.base_color * texel;
	if (pbr_draw.pbr_params.z > 0.0 && base.a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}

	let view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
	var dir_vis = vec3<f32>(1.0, 1.0, 1.0);
	var pt_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if ((pbr_draw.visibility.y & 262144u) == 0u) {
		if (scene_env.params.z > 0.5) {
			let dv = scene_dir_shadow(in.world_pos, n);
			dir_vis = vec3<f32>(dv, dv, dv);
		}
		if (scene_env.params.w > 0.5) {
			pt_vis = sample_point_shadow_atlas(in.world_pos, n);
		}
		if (scene_env.extra.x > 0.5) {
			spot_vis = sample_spot_shadow_atlas(in.world_pos, n);
		}
	}

	var toon: SmToonParams;
	toon.bands = f32((pbr_draw.visibility.w & 7u) + 1u);
	toon.key_only = (pbr_draw.visibility.w & 8u) != 0u;
	let base_threshold = f32(pbr_draw.visibility.w >> 16u) / 65535.0 * 2.0 - 1.0;
	toon.threshold = clamp(base_threshold - shift_val * mtoon.shift_rimlift.x, -1.0, 0.999);
	toon.smoothness = pbr_draw.ext_params.w;
	toon.shadow = pbr_draw.ext_params.xyz;
	let spec = pbr_draw.normal_matrix[3];
	let spec_bits = u32(spec.w);
	toon.spec = spec.xyz;
	toon.spec_size = f32(spec_bits & 4095u) / 4095.0;
	toon.spec_smooth = f32((spec_bits >> 12u) & 2047u) / 4094.0;
	toon.spec_strands = f32(spec_bits >> 23u);
	toon.view = view_dir;
	toon.axis = pbr_draw.model[1].xyz / max(length(pbr_draw.model[1].xyz), 0.000001);
	let face_bits = u32(pbr_draw.normal_matrix[2].w);
	toon.face_on = (face_bits & 1u) != 0u;
	toon.face_forward = sm_toon_oct_decode(pbr_draw.normal_matrix[0].w);
	toon.face_right = sm_toon_oct_decode(pbr_draw.normal_matrix[1].w);
	toon.face_smooth = f32((face_bits >> 1u) & 2047u) / 4094.0;
	toon.face_map_right = face_map_right;
	toon.face_map_left = face_map_left;
	toon.shade_direct_on = mtoon.shade_color.w > 0.5;
	let shade_lin = select(vec3<f32>(1.0, 1.0, 1.0), sm_mtoon_srgb_to_linear(shade_raw.rgb), mtoon.layers.x > 0.5);
	toon.shade_direct = mtoon.shade_color.rgb * shade_lin;
	toon.ramp_on = pbr_draw.toon_ext.y > 0.5;
	toon.ramp_full = pbr_draw.toon_ext.y > 1.5;

	let rim_strength = f32((pbr_draw.visibility.w >> 4u) & 4095u) / 4095.0;
	let ssao = textureSampleLevel(ssao_tex, ssao_samp, in.clip.xy * scene_env.viewport.xy, 0.0).r;
	var lit = shade_toon_clustered_layered(in.world_pos, n, base.rgb, toon, dir_vis, pt_vis, spot_vis, in.clip, pbr_draw.visibility.x, ssao);
	var sh_gi_contrib = vec3<f32>(0.0, 0.0, 0.0);
	if (probe_ibl.params.x > 0.0) {
		let sh_dir = evaluate_probe_irradiance_sh(n);
		let sh_uni = max(probe_ibl.sh[0].xyz * 0.28209479, vec3<f32>(0.0, 0.0, 0.0));
		let sh_gi = mix(sh_dir, sh_uni, mtoon.matcap_gi.w);
		sh_gi_contrib = sh_gi * (0.31830989 * probe_ibl.params.x * ssao);
		lit = lit + base.rgb * sh_gi_contrib;
	}
	let parametric_rim = mtoon.shift_rimlift.z > 0.5;
	if (parametric_rim || rim_strength > 0.0) {
		let rim_fresnel = pow(clamp(1.0 - clamp(dot(n, view_dir), 0.0, 1.0) + mtoon.shift_rimlift.y, 0.0, 1.0), max(mtoon.rim_params.w, 0.00001));
		let rim_lin = select(vec3<f32>(1.0, 1.0, 1.0), sm_mtoon_srgb_to_linear(rim_raw.rgb), mtoon.layers.w > 0.5);
		var rim_light = (lights.ambient.xyz + hemisphere_fill(n)) * ssao + sh_gi_contrib;
		let dir_count = lights.counts.x;
		for (var di: u32 = 0u; di < 4u; di = di + 1u) {
			if (di >= dir_count) {
				break;
			}
			if (!light_mask_matches(light_mask_u32(lights.dir_masks, di), pbr_draw.visibility.x)) {
				continue;
			}
			let dl = lights.directional[di];
			var vis: f32 = 1.0;
			var rad = dl.color.xyz;
			if (di == 0u) {
				vis = max(dir_vis.r, max(dir_vis.g, dir_vis.b));
				if (vis > 1e-4) {
					rad = rad * (dir_vis / vis);
				}
			}
			let dl_band = sm_toon_band(dot(n, dl.to_light.xyz), vis, toon);
			rim_light = rim_light + rad * dl_band;
		}
		let rim_mix = mix(vec3<f32>(1.0, 1.0, 1.0), rim_light, mtoon.layers2.y);
		var rim = mtoon.rim_params.xyz * rim_lin * rim_fresnel;
		if (!parametric_rim) {
			rim = sm_toon_rim(n, view_dir, rim_strength);
		}
		lit = lit + rim * rim_mix;
	}
	if (mtoon.shift_rimlift.w > 0.5) {
		let mc_lin = sm_mtoon_srgb_to_linear(matcap_raw.rgb);
		lit = lit + mtoon.matcap_gi.xyz * mc_lin;
	}
	lit = lit + pbr_draw.emissive.rgb * emissive_texel.rgb;
	let fogged = select(apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog), lit, (pbr_draw.visibility.y & 524288u) != 0u);
`

func mtoonShaderWGSL(fallback, linear, colored bool) string {
	clustered, tail := toonClusteredStorageWGSL, litFragmentTailWGSL
	if fallback {
		clustered = toonClusteredFallbackWGSL
	}
	if linear {
		tail = linearFragmentTailWGSL
	}
	return toonShaderPreludeWGSL(fallback, colored) + toonLightingWGSL + clustered + mtoonExtWGSL + coloredBaseExpr(mtoonFragmentBodyWGSL, colored) + tail
}

func (r *Renderer) ensureMToonTexLayout() error {
	if r.mtoonTexLayout != nil {
		return nil
	}
	baseCount := uint32(2 * (1 + materialMapCount))
	entries := make([]gpu.BindGroupLayoutEntry, 0, baseCount+3)
	for b := uint32(0); b < baseCount; b += 2 {
		entries = append(entries,
			gpu.BindGroupLayoutEntry{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler})
	}
	entries = append(entries,
		gpu.BindGroupLayoutEntry{Binding: baseCount, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		gpu.BindGroupLayoutEntry{Binding: baseCount + 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		gpu.BindGroupLayoutEntry{Binding: baseCount + 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
	)
	var err error
	if r.mtoonTexLayout, err = r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label:   r.label + ".material.mtoon",
		Entries: entries,
	}); err != nil {
		return fmt.Errorf("scenemodel: mtoon texture layout: %w", err)
	}
	return nil
}

func (r *Renderer) createMToonPipelineGroup(g int, colored bool) error {
	if err := r.ensureMToonTexLayout(); err != nil {
		return err
	}
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	mod, err := r.litShaderModule(mtoonShaderWGSL(fallback, opts.LinearOutput, colored))
	if err != nil {
		return fmt.Errorf("scenemodel: compile mtoon shader: %w", err)
	}
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = r.mtoonTexLayout
	base, frontFace := g<<3, gpu.FrontCCW
	if base&mirroredPipeline != 0 {
		frontFace = gpu.FrontCW
	}
	vertexLayout, suffix := render3d.MeshVertexLayout(), ".mtoon"
	if colored {
		vertexLayout, suffix = render3d.ColoredVertexLayout(), ".colored.mtoon"
	}
	c := toonPipeIndex(colored)
	for id := base; id < base+8; id++ {
		if id&unlitPipeline != 0 {
			continue
		}
		cull, depth := pipelineState(id, depthFormat)
		target := gpu.ColorTargetState{Format: r.colorFormatFor(ShadingLit), WriteMask: gpu.ColorWriteAll}
		if id&2 != 0 {
			target.Blend = gpu.BlendAlpha()
		}
		pipe, err := r.createPartPipeline(gpu.PipelineDesc{
			Label:         fmt.Sprintf("%s.pipeline.%d%s", label, id, suffix),
			Layouts:       layouts,
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
			DepthStencil:  depth,
			Targets:       []gpu.ColorTargetState{target},
			SampleCount:   r.sampleCountFor(ShadingLit),
			Retained:      opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: mtoon pipeline %d: %w", id, err)
		}
		r.mtoonPipes[c][litPipeIndex(uint32(id))] = pipe
	}
	return nil
}

func (r *Renderer) ensureMToonPipelineGroups(groups uint16, colored bool) error {
	c := toonPipeIndex(colored)
	for g := 0; g < pipelineIDs>>3; g++ {
		if groups&(1<<g) == 0 || r.mtoonPipes[c][g<<2] != nil {
			continue
		}
		if err := r.createMToonPipelineGroup(g, colored); err != nil {
			for id := g << 2; id < g<<2+4; id++ {
				if p := r.mtoonPipes[c][id]; p != nil {
					_ = p.Close()
					r.mtoonPipes[c][id] = nil
				}
			}
			return err
		}
	}
	return nil
}

func (r *Renderer) ensureMToonPipelines() error {
	if err := r.ensureMToonPipelineGroups(r.mtoonPipeGroups[0], false); err != nil {
		return err
	}
	return r.ensureMToonPipelineGroups(r.mtoonPipeGroups[1], true)
}

func (r *Renderer) buildMToonMapArray(obj string, ts mtoonTexKey) (*gpu.Texture, *sharedSampler, [mtoonTexCount]float32, uint64, error) {
	var layerOf [mtoonTexCount]int
	var imgs [mtoonTexCount]image.Image
	var first *Texture
	w, h := 1, 1
	n := 0
	for i, t := range ts {
		layerOf[i] = -1
		if t == nil {
			continue
		}
		img := t.Image
		if img == nil && t.KTX2 != nil {
			dec, err := ktx2.DecodeRGBA(t.KTX2.Bytes, 0)
			if err != nil {
				return nil, nil, [mtoonTexCount]float32{}, 0, fmt.Errorf("scenemodel: object %q mtoon texture %s: decode KTX2: %w", obj, t.Name, err)
			}
			img = dec
		}
		if img == nil || img.Bounds().Empty() {
			return nil, nil, [mtoonTexCount]float32{}, 0, fmt.Errorf("scenemodel: object %q mtoon texture %s: no image", obj, t.Name)
		}
		imgs[i] = img
		layerOf[i] = n
		n++
		w, h = max(w, img.Bounds().Dx()), max(h, img.Bounds().Dy())
		if first == nil {
			first = t
		}
	}
	if maxSide := int(r.dev.Limits().MaxTextureDimension2D); maxSide > 0 {
		for w > maxSide || h > maxSide {
			w, h = max(w/2, 1), max(h/2, 1)
		}
	}
	arrayLayers := max(n, 1)
	tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     fmt.Sprintf("%s.mtoonmaps.%s", r.label, obj),
		Dimension: gpu.Dim2DArray,
		Width:     uint32(w),
		Height:    uint32(h),
		Layers:    uint32(arrayLayers),
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  r.opts.Retained,
	})
	if err != nil {
		return nil, nil, [mtoonTexCount]float32{}, 0, fmt.Errorf("scenemodel: object %q mtoon maps: %w", obj, err)
	}
	var totalBytes uint64
	if n == 0 {
		white := []byte{255, 255, 255, 255}
		r.dev.WriteTextureMip(tex, 0, 0, white, 4)
		totalBytes = 4
	} else {
		for i, img := range imgs {
			if img == nil {
				continue
			}
			pix := lobeMapPixels(img, w, h)
			r.dev.WriteTextureMip(tex, 0, uint32(layerOf[i]), pix, uint32(4*w))
			totalBytes += uint64(len(pix))
		}
	}
	sampOpts := render3d.SamplerLinearRepeat()
	if first != nil {
		sampOpts = first.Sampler
	}
	ss, err := r.acquireSampler(sampOpts)
	if err != nil {
		_ = tex.Close()
		return nil, nil, [mtoonTexCount]float32{}, 0, fmt.Errorf("scenemodel: object %q mtoon sampler: %w", obj, err)
	}
	var layerFloats [mtoonTexCount]float32
	for i, l := range layerOf {
		layerFloats[i] = float32(l + 1)
	}
	r.residentTextureBytes += totalBytes
	return tex, ss, layerFloats, totalBytes, nil
}

func (r *Renderer) acquireMToonMaps(obj string, ts mtoonTexKey) (*sharedMToonMaps, error) {
	if r.mtoonMapCache == nil {
		r.mtoonMapCache = make(map[mtoonTexKey]*sharedMToonMaps)
	}
	if cached, ok := r.mtoonMapCache[ts]; ok {
		cached.refs++
		return cached, nil
	}
	tex, ss, layers, bytes, err := r.buildMToonMapArray(obj, ts)
	if err != nil {
		return nil, err
	}
	mm := &sharedMToonMaps{
		key:     ts,
		tex:     tex,
		sampler: ss,
		layers:  layers,
		bytes:   bytes,
		refs:    1,
	}
	r.mtoonMapCache[ts] = mm
	return mm, nil
}

func (r *Renderer) releaseMToonMaps(mm *sharedMToonMaps) error {
	if mm == nil {
		return nil
	}
	mm.refs--
	if mm.refs > 0 {
		return nil
	}
	delete(r.mtoonMapCache, mm.key)
	var err error
	if mm.tex != nil {
		err = errors.Join(err, mm.tex.Close())
	}
	if mm.sampler != nil {
		r.releaseSampler(mm.sampler)
	}
	r.residentTextureBytes -= min(r.residentTextureBytes, mm.bytes)
	return err
}

func (r *Renderer) closeMToonPart(mp *mtoonPartGPU) error {
	if mp == nil {
		return nil
	}
	var err error
	if mp.group != nil {
		err = errors.Join(err, mp.group.Close())
	}
	if mp.uniform != nil {
		err = errors.Join(err, mp.uniform.Close())
		r.residentBufferBytes -= min(r.residentBufferBytes, mtoonUniformSize)
	}
	if mp.maps != nil {
		err = errors.Join(err, r.releaseMToonMaps(mp.maps))
	}
	return err
}

func (r *Renderer) releaseMToonPart(p *Part) {
	if r == nil || p == nil || r.mtoonParts == nil {
		return
	}
	if mp, ok := r.mtoonParts[p]; ok {
		_ = r.closeMToonPart(mp)
		delete(r.mtoonParts, p)
	}
}

func (r *Renderer) syncMToonPart(pr *partRecord, matSlot uint32, writeGPU bool) error {
	if pr == nil || pr.part == nil || int(matSlot) >= len(r.materials) {
		return nil
	}
	sm := r.materials[matSlot]
	if sm == nil || sm.state != resReady {
		return nil
	}
	if err := r.ensureMToonTexLayout(); err != nil {
		return err
	}
	if r.mtoonParts == nil {
		r.mtoonParts = make(map[*Part]*mtoonPartGPU)
	}
	ts := mtoonTextures(&pr.part.Material.Toon)
	mp := r.mtoonParts[pr.part]
	if mp == nil || mp.texKey != ts || mp.matSlot != matSlot || mp.mat != sm || mp.matGroup != sm.group {
		if mp != nil {
			_ = r.closeMToonPart(mp)
			delete(r.mtoonParts, pr.part)
		}
		mm, err := r.acquireMToonMaps(pr.drawable.Object, ts)
		if err != nil {
			return err
		}
		enc := encodeMToonUniform(&pr.part.Material, mm.layers, nil)
		buf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    fmt.Sprintf("%s.mtoon.u.%s", r.label, pr.drawable.Object),
			Size:     mtoonUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     enc,
			Retained: r.opts.Retained,
		})
		if err != nil {
			_ = r.releaseMToonMaps(mm)
			return err
		}
		r.residentBufferBytes += mtoonUniformSize
		baseCount := uint32(2 * (1 + materialMapCount))
		entries := append(r.materialBaseEntries(sm),
			gpu.BindGroupEntry{Binding: baseCount, Buffer: buf, Size: mtoonUniformSize},
			gpu.BindGroupEntry{Binding: baseCount + 1, Texture: mm.tex},
			gpu.BindGroupEntry{Binding: baseCount + 2, Sampler: mm.sampler.gpu.Sampler()},
		)
		bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:   fmt.Sprintf("%s.mtoon.bg.%s", r.label, pr.drawable.Object),
			Layout:  r.mtoonTexLayout,
			Entries: entries,
		})
		if err != nil {
			_ = buf.Close()
			r.residentBufferBytes -= min(r.residentBufferBytes, mtoonUniformSize)
			_ = r.releaseMToonMaps(mm)
			return err
		}
		mp = &mtoonPartGPU{
			matSlot:  matSlot,
			mat:      sm,
			matGroup: sm.group,
			texKey:   ts,
			uniform:  buf,
			maps:     mm,
			group:    bg,
		}
		r.mtoonParts[pr.part] = mp
		return nil
	}
	if writeGPU {
		var scratch [mtoonUniformSize]byte
		enc := encodeMToonUniform(&pr.part.Material, mp.maps.layers, scratch[:])
		r.dev.WriteBuffer(mp.uniform, 0, enc)
	}
	return nil
}

func (r *Renderer) mtoonPartFor(p *Part) *mtoonPartGPU {
	if r == nil || p == nil || r.mtoonParts == nil {
		return nil
	}
	return r.mtoonParts[p]
}

func (r *Renderer) closeMToonResources() error {
	var err error
	for p, mp := range r.mtoonParts {
		err = errors.Join(err, r.closeMToonPart(mp))
		delete(r.mtoonParts, p)
	}
	r.mtoonParts = nil
	for k, mm := range r.mtoonMapCache {
		mm.refs = 1
		err = errors.Join(err, r.releaseMToonMaps(mm))
		delete(r.mtoonMapCache, k)
	}
	r.mtoonMapCache = nil
	for _, set := range r.mtoonPipes {
		for _, p := range set {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	if r.mtoonTexLayout != nil {
		err = errors.Join(err, r.mtoonTexLayout.Close())
		r.mtoonTexLayout = nil
	}
	return err
}

func (r *Renderer) sortByRenderQueueOffset(draws []render3d.ResolvedDraw) {
	hasOffset := false
	for _, rd := range draws {
		if rd.PipelineID == fogVolumePipelineID {
			continue
		}
		if pr := r.partRecordFor(rd.ID); pr != nil && pr.part != nil && pr.part.Material.RenderQueueOffset != 0 {
			hasOffset = true
			break
		}
	}
	if !hasOffset {
		return
	}
	queueOf := func(rd render3d.ResolvedDraw) int {
		if rd.PipelineID == fogVolumePipelineID {
			return 0
		}
		if pr := r.partRecordFor(rd.ID); pr != nil && pr.part != nil {
			return pr.part.Material.RenderQueueOffset
		}
		return 0
	}
	slices.SortStableFunc(draws, func(a, b render3d.ResolvedDraw) int {
		qa, qb := queueOf(a), queueOf(b)
		if qa < qb {
			return -1
		}
		if qa > qb {
			return 1
		}
		return 0
	})
}
