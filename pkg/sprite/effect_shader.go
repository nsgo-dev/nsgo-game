package sprite

import (
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// MaxShaderPaletteEntries is the maximum number of PaletteSwap entries bound
// to the GPU sprite effect shader (EffectProgram). CPU rendering in Batch.Draw
// supports an arbitrary number of entries.
const MaxShaderPaletteEntries = 8

// spriteEffectSource is the Kage fragment shader compiled lazily by
// EffectProgram. It runs palette swap, tint, dissolve, solid-color flash or
// silhouette, and alpha outline on a single atlas frame without sampling
// neighboring frames or touching pixels outside the sprite's own view box.
const spriteEffectSource = `package main

// FrameRect is the frame's source rectangle (x, y, w, h) in atlas pixels.
var FrameRect vec4

// Pad is the transparent border in atlas pixels added on each side for Outline.
var Pad float

// FlashColor is the solid flash or silhouette RGB color, not premultiplied.
var FlashColor vec3

// FlashStrength blends sprite RGB toward FlashColor in [0, 1].
var FlashStrength float

// OutlineColor is the straight RGBA outline color.
var OutlineColor vec4

// OutlineThickness is the outline width in atlas pixels.
var OutlineThickness float

// OutlineThreshold is the minimum pixel alpha in (0, 1] treated as inside the silhouette.
var OutlineThreshold float

// DissolveThreshold erodes pixels whose noise value is below it, in [0, 1].
var DissolveThreshold float

// DissolveEdgeWidth is the glowing band width above DissolveThreshold.
var DissolveEdgeWidth float

// DissolveEdgeColor is the straight RGBA color of the dissolve edge.
var DissolveEdgeColor vec4

// DissolveSeed offsets the built-in hash noise when HasNoiseMap is 0.
var DissolveSeed float

// DissolveScale is the built-in noise cell size in atlas pixels (>= 1).
var DissolveScale float

// HasNoiseMap is > 0.5 when image1 holds a custom dissolve noise map.
var HasNoiseMap float

// SwapCount is the number of active entries in SwapFrom and SwapTo (0..8).
var SwapCount int

// SwapTolerance is the maximum per-channel sRGB difference in [0, 1] for a match.
var SwapTolerance float

// SwapFrom holds straight sRGB source colors in .rgb.
var SwapFrom [8]vec4

// SwapTo holds straight RGBA replacement colors.
var SwapTo [8]vec4

// Tint multiplies the sprite's straight RGBA channels (1,1,1,1 is identity).
var Tint vec4

// Alpha multiplies the final output opacity in [0, 1].
var Alpha float

// UseAtlasCoords is > 0.5 when invoked via Drawing.SetShader (where dst.xy is in
// atlas pixels and FrameRect is in atlas points). When <= 0.5 (Drawing.DrawShader
// or core.Shader), pos is in [0, rectSize] and FrameRect is already in atlas pixels.
var UseAtlasCoords float

// HasColorMatrix is > 0.5 when CMRow0..CMRow3 and CMOffset apply a 4x5
// straight-alpha color transform after Effect stages.
var HasColorMatrix float

var CMRow0 vec4
var CMRow1 vec4
var CMRow2 vec4
var CMRow3 vec4
var CMOffset vec4

func frameRectPx() vec4 {
	if UseAtlasCoords > 0.5 {
		ts := image0Size() / max(rectSize(), vec2(1))
		return vec4(FrameRect.xy*ts, FrameRect.zw*ts)
	}
	return FrameRect
}

func sampleFrame(p vec2, fr vec4) vec4 {
	if p.x < 0 || p.y < 0 || p.x >= fr.z || p.y >= fr.w {
		return vec4(0)
	}
	return image0At(fr.xy + p)
}

func hash2(cell vec2) float {
	v := dot(cell, vec2(127.1, 311.7)) + DissolveSeed*17.13
	return fract(sin(v) * 43758.5453)
}

func noiseAt(p vec2, fr vec4) float {
	if HasNoiseMap > 0.5 {
		uv := clamp(p/max(fr.zw, vec2(1)), vec2(0), vec2(0.999999))
		nc := image1At(uv * image1Size())
		return dot(nc.rgb, vec3(0.2126, 0.7152, 0.0722))
	}
	sc := max(DissolveScale, 1.0)
	if sc <= 1.0 {
		return hash2(floor(p))
	}
	g := p / sc
	i := floor(g)
	f := fract(g)
	u := f * f * (vec2(3.0) - 2.0*f)
	n00 := hash2(i)
	n10 := hash2(i + vec2(1, 0))
	n01 := hash2(i + vec2(0, 1))
	n11 := hash2(i + vec2(1, 1))
	return mix(mix(n00, n10, u.x), mix(n01, n11, u.x), u.y)
}

func evalSprite(p vec2, fr vec4) vec4 {
	c := sampleFrame(p, fr)
	if c.a <= 0 {
		return vec4(0)
	}
	if SwapCount > 0 {
		rgb := c.rgb / c.a
		for i := 0; i < 8; i++ {
			if i >= SwapCount {
				break
			}
			diff := abs(rgb - SwapFrom[i].rgb)
			if max(diff.x, max(diff.y, diff.z)) <= SwapTolerance+0.5/255.0 {
				na := c.a * SwapTo[i].a
				c = vec4(SwapTo[i].rgb*na, na)
				break
			}
		}
		if c.a <= 0 {
			return vec4(0)
		}
	}
	c = vec4(c.rgb*Tint.rgb*Tint.a, c.a*Tint.a)
	if c.a <= 0 {
		return vec4(0)
	}
	if DissolveThreshold > 0 {
		if DissolveThreshold >= 1 {
			return vec4(0)
		}
		n := noiseAt(p, fr)
		if n < DissolveThreshold {
			return vec4(0)
		}
		if DissolveEdgeWidth > 0 && n < DissolveThreshold+DissolveEdgeWidth && DissolveEdgeColor.a > 0 {
			c = vec4(mix(c.rgb, DissolveEdgeColor.rgb*c.a, DissolveEdgeColor.a), c.a)
		}
	}
	if FlashStrength > 0 {
		k := clamp(FlashStrength, 0, 1)
		c = vec4(mix(c.rgb, FlashColor*c.a, k), c.a)
	}
	return c
}

func Fragment(dst vec4, pos vec2) vec4 {
	fr := frameRectPx()
	var p vec2
	if UseAtlasCoords > 0.5 {
		p = dst.xy - fr.xy
	} else {
		size := max(rectSize(), vec2(1))
		uv := pos / size
		total := fr.zw + vec2(Pad*2)
		p = uv*total - vec2(Pad)
	}

	c := evalSprite(p, fr)
	if OutlineThickness > 0 && OutlineColor.a > 0 && c.a < 1 {
		r := max(OutlineThickness, 1.0)
		thresh := OutlineThreshold
		if thresh <= 0 {
			thresh = 1.0 / 255.0
		}
		hit := false
		// Sample concentric rings at ~1px intervals up to 8 rings so even thin
		// sprites with thick outlines stay solid on URI-only atlases; pixel-backed
		// atlases with OutlineThickness > 4 fall back to exact CPU EDT in Batch.Draw.
		rings := min(int(ceil(r)), 8)
		if rings < 1 {
			rings = 1
		}
		for i := 0; i < 16; i++ {
			ang := float(i) * 0.39269908169872414
			dir := vec2(cos(ang), sin(ang))
			for ring := 1; ring <= 8; ring++ {
				if ring > rings {
					break
				}
				dist := r * float(ring) / float(rings)
				if evalSprite(p+dir*dist, fr).a >= thresh {
					hit = true
					break
				}
			}
			if hit {
				break
			}
		}
		if hit {
			oa := OutlineColor.a * min(OutlineThickness, 1.0)
			outC := vec4(OutlineColor.rgb*oa, oa)
			c = c + outC*(1.0-c.a)
		}
	}
	if HasColorMatrix > 0.5 {
		a := clamp(c.a, 0.0, 1.0)
		rgb := vec3(0.0)
		if a > 0.00001 {
			rgb = clamp(c.rgb/a, 0.0, 1.0)
		}
		src := vec4(rgb, a)
		outR := clamp(dot(CMRow0, src)+CMOffset.x, 0.0, 1.0)
		outG := clamp(dot(CMRow1, src)+CMOffset.y, 0.0, 1.0)
		outB := clamp(dot(CMRow2, src)+CMOffset.z, 0.0, 1.0)
		outA := clamp(dot(CMRow3, src)+CMOffset.w, 0.0, 1.0)
		c = vec4(outR*outA, outG*outA, outB*outA, outA)
	}
	return c * clamp(Alpha, 0, 1)
}
`

var (
	effectProgMu   sync.Mutex
	effectProg     *core.ShaderProgram
	effectProgErr  error
	effectProgDone bool
)

// EffectProgram returns the compiled Kage GPU shader program for per-sprite
// flash, silhouette, alpha outline, dissolve and palette swap. It compiles on
// first call so apps that do not use GPU sprite shaders do not link the shader
// compiler.
func EffectProgram() (*core.ShaderProgram, error) {
	effectProgMu.Lock()
	defer effectProgMu.Unlock()
	if !effectProgDone {
		effectProg, effectProgErr = core.CompileShader(spriteEffectSource)
		effectProgDone = true
	}
	return effectProg, effectProgErr
}

// Uniforms builds the core.Uniforms map for EffectProgram from e, frame,
// atlasPixelScale (pixels per point; values <= 0 default to 1), tint and
// alpha. Callers may replace individual keys such as "FlashStrength" or
// "DissolveThreshold" with a core.AnimatedNode to animate on the platform's
// frame clock with no commit per frame. The uniforms describe frame upright at
// frame.X, frame.Y, so they do not fit a Rotated or Mesh frame's stored part.
func (e Effect) Uniforms(frame Frame, atlasPixelScale float32, tint core.Color, alpha float32) core.Uniforms {
	return e.uniformsWithOptions(frame, atlasPixelScale, tint, alpha, e.ReduceFlashes != nil && e.ReduceFlashes(), false, nil)
}

func (e Effect) uniformsWithOptions(frame Frame, atlasPixelScale float32, tint core.Color, alpha float32, reduceFlashes bool, useAtlasCoords bool, cm *ColorMatrix) core.Uniforms {
	scale := float64(atlasPixelScale)
	if !(scale > 0) || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1
	}
	pad := float64(e.Outline.padding())

	_, flashColor, flashStrength := effectiveFlash(&e, reduceFlashes)
	fr, fg, fb, _ := flashColor.Components()
	or, og, ob, oa := e.Outline.Color.Components()
	er, eg, eb, ea := e.Dissolve.EdgeColor.Components()

	var tr, tg, tb, ta float64 = 1, 1, 1, 1
	if tint != 0 && tint != untinted {
		tr, tg, tb, ta = tint.Components()
	}

	effAlpha := float64(alpha)
	if !(effAlpha > 0) || math.IsNaN(effAlpha) {
		effAlpha = 0
	} else if effAlpha > 1 || math.IsInf(effAlpha, 1) {
		effAlpha = 1
	}

	swapCount := min(len(e.PaletteSwap.Entries), MaxShaderPaletteEntries)
	swapFrom := make([]float64, MaxShaderPaletteEntries*4)
	swapTo := make([]float64, MaxShaderPaletteEntries*4)
	for i := range swapCount {
		entry := e.PaletteSwap.Entries[i]
		sr, sg, sb, sa := entry.From.Components()
		swapFrom[i*4+0], swapFrom[i*4+1], swapFrom[i*4+2], swapFrom[i*4+3] = sr, sg, sb, sa
		dr, dg, db, da := entry.To.Components()
		swapTo[i*4+0], swapTo[i*4+1], swapTo[i*4+2], swapTo[i*4+3] = dr, dg, db, da
	}

	hasNoise := 0.0
	if e.Dissolve.Noise != nil && !e.Dissolve.Noise.Bounds().Empty() {
		hasNoise = 1.0
	}

	frameRect := []float64{float64(frame.X) * scale, float64(frame.Y) * scale, float64(frame.W) * scale, float64(frame.H) * scale}
	useAtlas := 0.0
	if useAtlasCoords {
		useAtlas = 1.0
		// Under Drawing.SetShader, FrameRect is in atlas points and the shader scales it by image0Size()/rectSize().
		frameRect = []float64{float64(frame.X), float64(frame.Y), float64(frame.W), float64(frame.H)}
	}

	u := core.Uniforms{
		"FrameRect":         frameRect,
		"Pad":               pad,
		"FlashColor":        []float64{fr, fg, fb},
		"FlashStrength":     flashStrength,
		"OutlineColor":      []float64{or, og, ob, oa},
		"OutlineThickness":  e.Outline.thickness(),
		"OutlineThreshold":  float64(e.Outline.thresholdByte()) / 255.0,
		"DissolveThreshold": e.Dissolve.threshold(),
		"DissolveEdgeWidth": e.Dissolve.edgeWidth(),
		"DissolveEdgeColor": []float64{er, eg, eb, ea},
		"DissolveSeed":      float64(e.Dissolve.Seed),
		"DissolveScale":     e.Dissolve.scale(),
		"HasNoiseMap":       hasNoise,
		"SwapCount":         swapCount,
		"SwapTolerance":     float64(e.PaletteSwap.Tolerance) / 255.0,
		"SwapFrom":          swapFrom,
		"SwapTo":            swapTo,
		"Tint":              []float64{tr, tg, tb, ta},
		"Alpha":             effAlpha,
		"UseAtlasCoords":    useAtlas,
	}
	if cm != nil {
		s := sanitizeColorMatrix(*cm)
		u["HasColorMatrix"] = 1.0
		u["CMRow0"] = []float64{float64(s[0]), float64(s[1]), float64(s[2]), float64(s[3])}
		u["CMRow1"] = []float64{float64(s[5]), float64(s[6]), float64(s[7]), float64(s[8])}
		u["CMRow2"] = []float64{float64(s[10]), float64(s[11]), float64(s[12]), float64(s[13])}
		u["CMRow3"] = []float64{float64(s[15]), float64(s[16]), float64(s[17]), float64(s[18])}
		u["CMOffset"] = []float64{float64(s[4]), float64(s[9]), float64(s[14]), float64(s[19])}
	}
	return u
}

// maxGPUOutlineThickness is the maximum Outline.Thickness rendered on the GPU
// when CPU atlas pixels are readable. Thicker outlines fall back to exact CPU
// Euclidean distance transform so thin sprites never develop hollow gaps; URI-only
// atlases without readable pixels continue to execute on the GPU.
const maxGPUOutlineThickness = 4.0

// canRunEffectOnGPU reports whether fx can execute via EffectProgram on the GPU
// inside Batch.Draw (no CPU Custom hook, palette entries within shader limit,
// outline within GPU accuracy threshold when CPU pixels are available, and
// shader compiler available).
func canRunEffectOnGPU(fx *Effect, atlas *Atlas) (*core.ShaderProgram, bool) {
	if fx == nil || fx.Custom != nil || len(fx.PaletteSwap.Entries) > MaxShaderPaletteEntries {
		return nil, false
	}
	if fx.Outline.active() && fx.Outline.thickness() > maxGPUOutlineThickness && atlasHasReadablePixels(atlas) {
		return nil, false
	}
	prog, err := EffectProgram()
	if err != nil || prog == nil {
		return nil, false
	}
	return prog, true
}

func atlasHasReadablePixels(atlas *Atlas) bool {
	if atlas == nil {
		return false
	}
	return atlas.Image.Pixels != nil || len(atlas.Image.Data) > 0
}

// atlasPixelScaleForDraw estimates pixels per point for atlas without requiring
// CPU pixels (using Pixels, or PageWidth/Size.Width when available, else 1).
func atlasPixelScaleForDraw(atlas *Atlas, img core.ImageSource) (pxPerPtX, pxPerPtY float64) {
	if img.Pixels != nil {
		return atlasPixelScale(img, img.Pixels)
	}
	if atlas != nil && img.Size.Width > 0 && img.Size.Height > 0 && atlas.PageWidth > 0 && atlas.PageHeight > 0 {
		return float64(atlas.PageWidth) / float64(img.Size.Width), float64(atlas.PageHeight) / float64(img.Size.Height)
	}
	return 1, 1
}

// drawEffectGPU renders s with its active Effect (and optional composed ColorMatrix)
// via Drawing.SetShader and EffectProgram, working on both pixel-buffer and URI-only
// atlases without per-frame CPU pixel buffer allocation.
func (s *Sprite) drawEffectGPU(d *core.Drawing, atlas *Atlas, img core.ImageSource, prog *core.ShaderProgram, batchReduceFlashes bool, cm *ColorMatrix, noiseSlot *effectNoiseCache) {
	fx := s.Effect
	reduceFlashes := batchReduceFlashes
	if fx.ReduceFlashes != nil {
		reduceFlashes = fx.ReduceFlashes()
	}

	var tint core.Color
	if s.tinted() {
		tint = s.Tint
	}
	u := fx.uniformsWithOptions(s.Frame, 1, tint, 1, reduceFlashes, true, cm)

	var paint core.ShaderPaint
	if fx.Dissolve.Noise != nil && !fx.Dissolve.Noise.Bounds().Empty() {
		if noiseSrc, ok := noiseSlot.resolve(fx.Dissolve.Noise); ok {
			paint = prog.Paint(u, noiseSrc)
		} else {
			u["HasNoiseMap"] = 0.0
			paint = prog.Paint(u)
		}
	} else {
		paint = prog.Paint(u)
	}
	s.registerEffectReference(paint, img, reduceFlashes, cm)

	f := s.Frame
	pad := fx.Outline.padding()
	pxPerPtX, pxPerPtY := atlasPixelScaleForDraw(atlas, img)
	padPtX := float32(float64(pad) / pxPerPtX)
	padPtY := float32(float64(pad) / pxPerPtY)

	sx := f.X - padPtX
	sy := f.Y - padPtY
	sw := f.W + 2*padPtX
	sh := f.H + 2*padPtY
	lx := f.OffsetX - padPtX
	ly := f.OffsetY - padPtY

	masked := s.Mask != nil && s.Mask.state() == maskActive
	m := s.transform()
	plain := m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0
	blended := s.Blend != core.CompositeSourceOver

	if masked && s.Mask.needsOffscreen() {
		outerSaved := blended || s.Alpha < 1
		if outerSaved {
			d.Save()
			if blended {
				d.SetComposite(s.Blend)
			}
			if s.Alpha < 1 {
				d.SetAlpha(s.Alpha)
			}
		}
		s.Mask.drawOffscreen(d, func(md *core.Drawing) {
			md.Save()
			md.SetShader(paint)
			if plain {
				md.DrawImageFrom(img, sx, sy, sw, sh, m.Tx+m.A*lx, m.Ty+m.D*ly, m.A*sw, m.D*sh)
			} else {
				md.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
				md.DrawImageFrom(img, sx, sy, sw, sh, lx, ly, sw, sh)
			}
			md.ClearShader()
			md.Restore()
		})
		if outerSaved {
			d.Restore()
		}
		return
	}

	d.Save()
	if masked {
		s.Mask.clip(d)
	}
	if blended {
		d.SetComposite(s.Blend)
	}
	if s.Alpha < 1 {
		d.SetAlpha(s.Alpha)
	}
	d.SetShader(paint)
	if plain {
		d.DrawImageFrom(img, sx, sy, sw, sh, m.Tx+m.A*lx, m.Ty+m.D*ly, m.A*sw, m.D*sh)
	} else {
		d.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
		d.DrawImageFrom(img, sx, sy, sw, sh, lx, ly, sw, sh)
	}
	d.ClearShader()
	d.Restore()
}

// EffectShader returns a core.Shader node that renders s through EffectProgram
// on the GPU, reading atlas.Image as image0 (and Dissolve.Noise as image1 when
// set). It works with URI atlases as well as pixel buffers and embedded bytes
// on GPU-backed targets (Metal, Direct3D 11, OpenGL, GLES 3.0 and WebGL 2).
//
// The returned Shader's Style sets Width and Height to the sprite's scaled
// frame size plus any outline padding; callers position it in their layout or
// override Uniforms entries with AnimatedNode values.
//
// It returns an error for a Rotated or Mesh frame, which the shader can only
// read as its stored rectangle; draw such a sprite through a Batch instead.
func EffectShader(atlas *Atlas, s Sprite) (core.Shader, error) {
	if s.Frame.Rotated || s.Frame.Mesh != nil {
		return core.Shader{}, fmt.Errorf("sprite: EffectShader cannot draw frame %q: it is rotated or polygon-packed; draw the sprite with a Batch", s.Frame.Name)
	}
	prog, err := EffectProgram()
	if err != nil {
		return core.Shader{}, err
	}
	var fx Effect
	if s.Effect != nil {
		fx = *s.Effect
	}
	var scale float32 = 1
	var images []core.ImageSource
	if atlas != nil {
		if atlas.Image.Pixels != nil {
			px, _ := atlasPixelScale(atlas.Image, atlas.Image.Pixels)
			scale = float32(px)
		}
		images = append(images, atlas.Image)
	}
	if fx.Dissolve.Noise != nil && !fx.Dissolve.Noise.Bounds().Empty() {
		if rgba := imageToPremulRGBA(fx.Dissolve.Noise); rgba != nil {
			images = append(images, core.ImageSource{
				Pixels:  rgba,
				Version: 1,
				Size:    core.Size{Width: core.Points(rgba.Rect.Dx()), Height: core.Points(rgba.Rect.Dy())},
			})
		}
	}

	padPt := float32(fx.Outline.padding()) / scale
	w := (s.Frame.W + 2*padPt) * float32(math.Abs(float64(s.ScaleX)))
	h := (s.Frame.H + 2*padPt) * float32(math.Abs(float64(s.ScaleY)))

	return core.Shader{
		Program:  prog,
		Uniforms: fx.Uniforms(s.Frame, scale, s.Tint, s.Alpha),
		Images:   images,
		Style: core.Style{
			Width:  core.Pt(core.Points(w)),
			Height: core.Pt(core.Points(h)),
		},
	}, nil
}
