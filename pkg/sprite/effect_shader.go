package sprite

//go:generate go tool nsgo shader shaders/blur_1d.kage shaders/color_matrix.kage shaders/color_matrix_rect.kage shaders/drop_shadow.kage shaders/effect.kage shaders/glow.kage

import (
	_ "embed"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// MaxShaderPaletteEntries is the maximum number of PaletteSwap entries bound
// to the GPU sprite effect shader (EffectProgram). CPU rendering in Batch.Draw
// supports an arbitrary number of entries.
const MaxShaderPaletteEntries = 8

// spriteEffectIR is the Kage fragment shader EffectProgram loads, compiled
// from shaders/effect.kage. It runs palette swap, tint, dissolve, solid-color flash or
// silhouette, and alpha outline on a single atlas frame without sampling
// neighboring frames or touching pixels outside the sprite's own view box.
//
//go:embed shaders/effect.nsgoir
var spriteEffectIR []byte

var (
	effectProgMu   sync.Mutex
	effectProg     *core.ShaderProgram
	effectProgErr  error
	effectProgDone bool
)

// EffectProgram returns the Kage GPU shader program for per-sprite flash,
// silhouette, alpha outline, dissolve and palette swap. It is decoded from its
// precompiled IR on first call, so games do not link the shader compiler.
func EffectProgram() (*core.ShaderProgram, error) {
	effectProgMu.Lock()
	defer effectProgMu.Unlock()
	if !effectProgDone {
		effectProg, effectProgErr = core.LoadShaderIR(spriteEffectIR)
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
