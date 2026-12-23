package sprite

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/shaderref"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

// Sprite is a frame of an atlas placed in a drawing: moved, turned, scaled, flipped, faded, tinted, blended and masked about its origin.
//
// Its zero value draws nothing, as its scale and alpha are 0: NewSprite returns one at full size and opacity. Nor does a sprite whose position, origin, rotation, scale, skew or alpha is NaN or infinite.
//
// Tint recolors only the sprite's own pixels, leaving what is drawn under it unchanged; Blend sets how the sprite mixes with what is already drawn under it, as Drawing.SetComposite does.
type Sprite struct {
	// Frame is the picture it draws now; a zero Frame draws nothing.
	Frame Frame
	// X and Y are where its origin goes in the drawing.
	X, Y float32
	// OriginX and OriginY are the point of the untrimmed frame, in its points from its top left, that sits at X, Y and that it turns and scales about. On a frame with FlipX or FlipY they are a point of the stored picture, which the frame's flip mirrors along with it.
	OriginX, OriginY float32
	// Rotation turns it about its origin, in radians, clockwise on the screen.
	Rotation float32
	// ScaleX and ScaleY scale it about its origin; a negative one mirrors it there.
	ScaleX, ScaleY float32
	// SkewX and SkewY tilt the sprite's local axes about its origin, in radians:
	// SkewX tilts +Y toward +X and SkewY tilts +X toward +Y, matching math2d.TRSSkew.
	SkewX, SkewY float32
	// FlipX and FlipY mirror the picture inside its untrimmed frame, left to right and top to bottom, before it is placed, so the origin keeps its place in the frame's box. They mirror on top of the frame's own FlipX and FlipY, so either one undoes the other.
	FlipX, FlipY bool
	// Alpha is its opacity, from 0, which draws nothing, to 1. It replaces the drawing's alpha for the sprite, as Drawing.SetAlpha does, so Drawing.SetAlpha around Batch.Draw fades only the sprites at full opacity: to fade a group, set Batch.Alpha, which multiplies into every sprite's Alpha.
	Alpha float32
	// Tint multiplies each of the picture's sRGB and alpha channels by the matching channel of a color before the sprite is composited, as Drawing.DrawTintedImageFrom does: core.RGB(0xff0000) keeps only its red, and a tint's alpha fades it on top of Alpha. Transparent pixels stay transparent, so the tint never reaches what is drawn under the sprite. The zero value, like opaque white, leaves the picture as it is, and any other tint with alpha 0 draws nothing. To fade a sprite out, lower Alpha rather than the tint's alpha: a tint that reaches transparent black is the zero value and draws the picture unchanged.
	Tint core.Color
	// Blend is how the sprite mixes with what is already in the drawing, as Drawing.SetComposite does; the zero value is CompositeSourceOver.
	Blend core.CompositeOp
	// Mask, if set, clips the sprite to a shape in the drawing's coordinates before drawing it.
	Mask *Mask
	// Effect, if set, applies per-sprite visual effects (solid-color flash or silhouette, alpha outline, dissolve, palette swap, or a custom pixel hook) to this sprite's pixels alone, leaving neighboring sprites and anything drawn under the sprite unchanged. A nil or inactive Effect keeps the sprite on Batch's DrawAtlas fast path. When GPU shaders are available and Custom is nil (with at most MaxShaderPaletteEntries palette entries), Batch.Draw runs Effect on the GPU via Drawing.SetShader (including on URI-only atlases), falling back to the CPU effect buffer otherwise.
	Effect *Effect
	// Shader, if non-zero, shades this sprite via Drawing.SetShader (binding the atlas image as image0 and the paint's own auxiliary images as image1..image3). When set, it takes precedence over Sprite.Effect, ColorMatrix, and Batch.Shader. Consecutive DrawAtlas-eligible sprites sharing the identical ShaderPaint stay batched in one DrawAtlas call.
	Shader core.ShaderPaint
	// ColorMatrix, if non-nil, applies a row-major 4x5 straight-alpha RGBA color transform to this sprite's pixels (unpremultiplying before applying the matrix and re-premultiplying afterward so transparent pixels stay transparent). When Batch.ColorMatrix is also set, Sprite.ColorMatrix applies first followed by Batch.ColorMatrix. Runs via Drawing.SetShader (preserving DrawAtlas batching across identical matrices) with automatic CPU fallback under -tags nsgo_noshader.
	ColorMatrix *ColorMatrix
	// Filters, if non-nil and active, captures this sprite into a reusable padded core.OffscreenCanvas and applies the composable 2D filter stack (DropShadow, Glow, Blur, ColorMatrix, or postfx.Chain) before compositing into the drawing.
	Filters *FilterStack
	// Z orders the sprites of a batch: a higher Z draws over a lower one, and sprites with the same Z draw in the batch's order.
	Z int
}

// NewSprite returns a sprite of f at full size and opacity, its origin at the frame's pivot (the top left when f has none).
func NewSprite(f Frame) Sprite {
	return Sprite{Frame: f, OriginX: f.PivotX, OriginY: f.PivotY, ScaleX: 1, ScaleY: 1, Alpha: 1}
}

// Pos returns the sprite's position (X, Y) in the drawing.
func (s Sprite) Pos() math2d.Vec2 { return math2d.Vec2{X: s.X, Y: s.Y} }

// Origin returns the sprite's origin (OriginX, OriginY) in its untrimmed frame.
func (s Sprite) Origin() math2d.Vec2 { return math2d.Vec2{X: s.OriginX, Y: s.OriginY} }

// Scale returns the sprite's scale (ScaleX, ScaleY).
func (s Sprite) Scale() math2d.Vec2 { return math2d.Vec2{X: s.ScaleX, Y: s.ScaleY} }

// Skew returns the sprite's angular skew (SkewX, SkewY) in radians.
func (s Sprite) Skew() math2d.Vec2 { return math2d.Vec2{X: s.SkewX, Y: s.SkewY} }

// Transform returns the 2D affine transform taking a point of the untrimmed frame, as the atlas stores it, to the drawing: mirrored in the frame's box when flipped, moved so the origin is at (0, 0), scaled, skewed, turned and moved to (X, Y). A frame's own FlipX and FlipY mirror its origin along with its picture, and the sprite's FlipX and FlipY then mirror the picture alone.
func (s Sprite) Transform() math2d.Affine {
	return s.transform()
}

func (s *Sprite) transform() math2d.Affine {
	skewed := s.SkewX != 0 || s.SkewY != 0
	if !s.mirrored() {
		if !skewed {
			if s.Rotation == 0 {
				if s.OriginX == 0 && s.OriginY == 0 {
					return math2d.Affine{A: s.ScaleX, D: s.ScaleY, Tx: s.X, Ty: s.Y}
				}
				return math2d.Affine{
					A:  s.ScaleX,
					D:  s.ScaleY,
					Tx: s.ScaleX*(-s.OriginX) + s.X,
					Ty: s.ScaleY*(-s.OriginY) + s.Y,
				}
			}
			sn, cs := math.Sincos(float64(s.Rotation))
			a := float32(cs * float64(s.ScaleX))
			b := float32(sn * float64(s.ScaleX))
			c := float32(-sn * float64(s.ScaleY))
			d := float32(cs * float64(s.ScaleY))
			return math2d.Affine{
				A:  a,
				B:  b,
				C:  c,
				D:  d,
				Tx: a*(-s.OriginX) + c*(-s.OriginY) + s.X,
				Ty: b*(-s.OriginX) + d*(-s.OriginY) + s.Y,
			}
		}
		m := math2d.TRSSkew(s.Pos(), s.Rotation, s.Scale(), s.Skew())
		if s.OriginX == 0 && s.OriginY == 0 {
			return m
		}
		return math2d.Affine{
			A:  m.A,
			B:  m.B,
			C:  m.C,
			D:  m.D,
			Tx: m.A*(-s.OriginX) + m.C*(-s.OriginY) + m.Tx,
			Ty: m.B*(-s.OriginX) + m.D*(-s.OriginY) + m.Ty,
		}
	}
	w, h := s.Frame.Width, s.Frame.Height
	if w == 0 && h == 0 {
		w, h = s.Frame.W, s.Frame.H
	}
	ox, oy := s.OriginX, s.OriginY
	if s.Frame.FlipX {
		ox = w - ox
	}
	if s.Frame.FlipY {
		oy = h - oy
	}
	var fx, tx float32 = 1, 0
	if s.FlipX != s.Frame.FlipX {
		fx, tx = -1, w
	}
	var fy, ty float32 = 1, 0
	if s.FlipY != s.Frame.FlipY {
		fy, ty = -1, h
	}
	if s.Rotation == 0 && !skewed {
		return math2d.Affine{
			A:  fx * s.ScaleX,
			D:  fy * s.ScaleY,
			Tx: s.ScaleX*(tx-ox) + s.X,
			Ty: s.ScaleY*(ty-oy) + s.Y,
		}
	}
	local := math2d.Affine{A: fx, D: fy, Tx: tx - ox, Ty: ty - oy}
	return math2d.TRSSkew(s.Pos(), s.Rotation, s.Scale(), s.Skew()).Mul(local)
}

// mirrored reports whether the sprite or its frame is flipped.
func (s *Sprite) mirrored() bool {
	return s.FlipX || s.FlipY || s.Frame.FlipX || s.Frame.FlipY
}

// PointWorld returns the named image point of s.Frame transformed into world (drawing) coordinates,
// with FlipX, FlipY, OriginX, OriginY, ScaleX, ScaleY, SkewX, SkewY, Rotation, and (X, Y) applied.
// It returns (zero, false) when s.Frame has no point with that name.
func (s Sprite) PointWorld(name string) (math2d.Vec2, bool) {
	p, ok := s.Frame.Point(name)
	if !ok {
		return math2d.Vec2{}, false
	}
	return s.Transform().TransformPoint(p), true
}

// ShapesWorld returns s.Frame.Shapes transformed into world (drawing) coordinates with FlipX, FlipY,
// OriginX, OriginY, ScaleX, ScaleY, SkewX, SkewY, Rotation, and (X, Y) applied. When the transform mirrors the sprite
// (negative determinant), each polygon's vertices are reversed so every polygon keeps clockwise winding
// in Y-down screen space. It returns nil when s.Frame has no shapes, scale is zero, or the transform is non-finite.
func (s Sprite) ShapesWorld() [][]math2d.Vec2 {
	if len(s.Frame.Shapes) == 0 || s.ScaleX == 0 || s.ScaleY == 0 {
		return nil
	}
	if !finite(s.X) || !finite(s.Y) || !finite(s.OriginX) || !finite(s.OriginY) || !finite(s.Rotation) || !finite(s.ScaleX) || !finite(s.ScaleY) || !finite(s.SkewX) || !finite(s.SkewY) {
		return nil
	}
	m := s.Transform()
	mirrored := m.A*m.D-m.B*m.C < 0
	out := make([][]math2d.Vec2, 0, len(s.Frame.Shapes))
	for _, poly := range s.Frame.Shapes {
		if len(poly) < 3 {
			continue
		}
		pts := make([]math2d.Vec2, len(poly))
		for i, p := range poly {
			pts[i] = m.TransformPoint(p)
		}
		if mirrored {
			slices.Reverse(pts)
		}
		out = append(out, pts)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Bounds returns the axis-aligned bounding rectangle of the sprite's untrimmed frame in the drawing,
// or the zero Rect when the sprite has an empty frame or zero scale.
func (s Sprite) Bounds() math2d.Rect {
	if s.Frame.W <= 0 || s.Frame.H <= 0 || s.ScaleX == 0 || s.ScaleY == 0 {
		return math2d.Rect{}
	}
	w, h := s.Frame.Width, s.Frame.Height
	if w == 0 && h == 0 {
		w, h = s.Frame.W, s.Frame.H
	}
	return s.Transform().TransformRect(math2d.Rect{W: w, H: h})
}

// paddedBounds returns Bounds expanded by any active Outline padding in local
// sprite space (so rotated outlines never clip at corners) and optionally by
// s.Filters padding in target coordinates.
func (s *Sprite) paddedBounds(includeFilters bool) math2d.Rect {
	if s == nil || s.hidden() {
		return math2d.Rect{}
	}
	w, h := s.Frame.Width, s.Frame.Height
	if w == 0 && h == 0 {
		w, h = s.Frame.W, s.Frame.H
	}
	local := math2d.Rect{W: w, H: h}
	if s.Effect != nil {
		if pad := s.Effect.OutlinePadding(); pad > 0 {
			p := float32(pad)
			local = math2d.Rect{X: -p, Y: -p, W: w + 2*p, H: h + 2*p}
		}
	}
	b := s.Transform().TransformRect(local)
	if b.Empty() {
		return math2d.Rect{}
	}
	if includeFilters && s.Filters != nil && s.Filters.Active() {
		fp := s.Filters.Padding()
		b.X -= fp.Left
		b.Y -= fp.Top
		b.W += fp.Left + fp.Right
		b.H += fp.Top + fp.Bottom
	}
	return b
}

// Batch draws sprites of one atlas into a drawing, in Z order. A batch with no Atlas draws nothing.
type Batch struct {
	// Stats, when not nil, counts the batch's draw submissions and why sprites drew on their own. Draw adds to it and never resets it.
	Stats *DrawCounter
	// Atlas is where the sprites' frames are.
	Atlas *Atlas
	// Sprites are the sprites it draws.
	Sprites []*Sprite
	// Alpha multiplies into every sprite's Alpha when Draw draws it, as scene.Layer.Opacity does, so a group of sprites, faded or not, fades alike; Batch.Sprites is never changed. The zero value, like 1 and above, draws the sprites at their own Alpha, and a negative or non-finite one draws nothing, as GraphicsFill.Alpha does.
	Alpha float32
	// Mask, if set, clips the whole batch to a shape in the drawing's coordinates.
	Mask *Mask
	// Shader, if non-zero, shades sprites in the batch via Drawing.SetShader unless overridden by a sprite's own Shader, Effect, or ColorMatrix. Consecutive DrawAtlas-eligible sprites sharing the batch's Shader stay batched in one DrawAtlas call. Shader state is always cleared and restored before Batch.Draw returns.
	Shader core.ShaderPaint
	// ColorMatrix, if non-nil, applies a 4x5 straight-alpha RGBA color transform to every sprite in the batch (composed after any per-sprite ColorMatrix). Ignored for sprites that use a custom Sprite.Shader or when Batch.Shader is set without a per-sprite ColorMatrix/Effect.
	ColorMatrix *ColorMatrix
	// Filters, if non-nil and active, captures the entire batch into a reusable padded core.OffscreenCanvas and applies the composable 2D filter stack once over the composited batch before drawing into the target drawing.
	Filters *FilterStack
	// ReduceFlashes, when set, is asked once per Draw and applies to every sprite in the batch whose Effect has an active Flash and no per-effect ReduceFlashes callback of its own: Flash.Strength is capped at ReducedFlashStrength (0.2) and saturated-red flash colors are desaturated. Pass an a11y.Assist's ReduceFlashes.
	ReduceFlashes func() bool

	order []*Sprite
	// fadedSprites holds the copies of the sprites, with Batch.Alpha multiplied into their Alpha, that Draw draws in their place while Batch.Alpha is below 1.
	fadedSprites []Sprite
	// sprites is the run of DrawAtlas sprites that Draw is collecting, lone is its first sprite, faded whether its sprites have an Alpha below 1, and runShader the shared ShaderPaint for the run.
	sprites   []core.AtlasSprite
	lone      *Sprite
	faded     bool
	runShader core.ShaderPaint
	// meshVerts are the triangles of the run of mesh-frame sprites that Draw is collecting, meshSprites how many sprites they are, meshFaded whether those sprites have an Alpha below 1, and meshShader the run's shared ShaderPaint.
	meshVerts   []core.CanvasVertex
	meshSprites int
	meshFaded   bool
	meshShader  core.ShaderPaint
	// fxPool holds reusable per-slot pixel buffers for CPU Effect / ColorMatrix fallback.
	fxPool     []effectSlot
	noiseCache effectNoiseCache
	// cmCache caches the last GPU ColorMatrix ShaderPaint so consecutive sprites with identical ColorMatrix values share one DrawAtlas run.
	cmCacheValid bool
	cmCacheMat   ColorMatrix
	cmCachePaint core.ShaderPaint
}

// alpha returns the opacity Batch.Alpha multiplies into its sprites: 1 for the zero value and finite values of 1 and above, and 0 for a negative or non-finite one.
func (b *Batch) alpha() float32 {
	if !finite(b.Alpha) || b.Alpha < 0 {
		return 0
	}
	if b.Alpha == 0 || b.Alpha >= 1 {
		return 1
	}
	return b.Alpha
}

func (b *Batch) colorMatrixPaint(m ColorMatrix) (core.ShaderPaint, bool) {
	scm := sanitizeColorMatrix(m)
	if b.cmCacheValid && b.cmCacheMat == scm {
		// The cached paint was registered when it was made, possibly many frames ago; the per-draw Effect paints registered since may have pushed its CPU reference out of shaderref, so keep it current for the drawing that uses it now.
		if shaderref.Enabled() {
			if _, ok := shaderref.Lookup(b.cmCachePaint); !ok {
				registerColorMatrixReference(b.cmCachePaint, scm)
			}
		}
		return b.cmCachePaint, true
	}
	paint, err := scm.Paint()
	if err != nil || paint == (core.ShaderPaint{}) {
		return core.ShaderPaint{}, false
	}
	b.cmCacheValid = true
	b.cmCacheMat = scm
	b.cmCachePaint = paint
	return paint, true
}

func (b *Batch) effectiveColorMatrix(s *Sprite) *ColorMatrix {
	if s.ColorMatrix == nil && b.ColorMatrix == nil {
		return nil
	}
	var m ColorMatrix
	switch {
	case s.ColorMatrix != nil && b.ColorMatrix != nil:
		m = sanitizeColorMatrix(*b.ColorMatrix).Mul(sanitizeColorMatrix(*s.ColorMatrix))
	case s.ColorMatrix != nil:
		m = sanitizeColorMatrix(*s.ColorMatrix)
	default:
		m = sanitizeColorMatrix(*b.ColorMatrix)
	}
	if isIdentityColorMatrix(m) {
		return nil
	}
	return &m
}

// resolveSpriteShading determines how s is shaded inside Batch.Draw with
// deterministic precedence:
//  1. Sprite.Shader (custom per-sprite GPU shader)
//  2. Sprite.Effect (GPU EffectProgram when eligible, CPU fallback otherwise; composes with ColorMatrix)
//  3. Sprite.ColorMatrix (composed with Batch.ColorMatrix; Sprite.Tint composes before ColorMatrix)
//  4. Batch.Shader (custom per-batch GPU shader)
//  5. Batch.ColorMatrix (Sprite.Tint composes before ColorMatrix)
//
// tintBaked is true when s.Tint was folded into the returned ColorMatrix
// ShaderPaint so the caller draws with DrawImageFrom rather than applying Tint
// a second time after the shader.
func (b *Batch) resolveSpriteShading(s *Sprite) (paint core.ShaderPaint, effCM *ColorMatrix, useEffect bool, cpuCM bool, tintBaked bool) {
	if s.Shader != (core.ShaderPaint{}) {
		return s.Shader, nil, false, false, false
	}
	effCM = b.effectiveColorMatrix(s)
	if s.effectActive() {
		return core.ShaderPaint{}, effCM, true, false, false
	}
	if s.ColorMatrix != nil && effCM != nil {
		m := *effCM
		baked := false
		if s.tinted() {
			m = m.Mul(tintColorMatrix(s.Tint))
			baked = true
		}
		if cmPaint, ok := b.colorMatrixPaint(m); ok {
			return cmPaint, nil, false, false, baked
		}
		return core.ShaderPaint{}, effCM, false, true, false
	}
	if b.Shader != (core.ShaderPaint{}) {
		return b.Shader, nil, false, false, false
	}
	if effCM != nil {
		m := *effCM
		baked := false
		if s.tinted() {
			m = m.Mul(tintColorMatrix(s.Tint))
			baked = true
		}
		if cmPaint, ok := b.colorMatrixPaint(m); ok {
			return cmPaint, nil, false, false, baked
		}
		return core.ShaderPaint{}, effCM, false, true, false
	}
	return core.ShaderPaint{}, nil, false, false, false
}

// ContentBounds returns the union bounding rectangle of all visible sprites in
// b, including any active per-sprite Outline or FilterStack overflow padding.
// Returns the zero Rect when b has no visible sprites.
func (b *Batch) ContentBounds() math2d.Rect {
	if b == nil || b.Atlas == nil {
		return math2d.Rect{}
	}
	var union math2d.Rect
	has := false
	for _, s := range b.Sprites {
		if s == nil || s.hidden() {
			continue
		}
		r := s.paddedBounds(true)
		if r.Empty() || !finite(r.X) || !finite(r.Y) || !finite(r.W) || !finite(r.H) {
			continue
		}
		if !has {
			union = r
			has = true
		} else {
			union = union.Union(r)
		}
	}
	return union
}

// Draw draws the batch's sprites into d, lowest Z first, and leaves d's state (including any active shader) as it found it.
//
// Each sprite's Alpha replaces d's alpha (see Sprite.Alpha), so to fade the whole batch set Batch.Alpha rather than calling Drawing.SetAlpha around Draw: Drawing.SetAlpha fades only the sprites at full opacity.
//
// Consecutive sprites (in Z order) that are only moved, turned and scaled evenly, with zero skew, the default blend, no tint, no mask, no active effect, no active per-sprite filter, and the same effective ShaderPaint (including identical ColorMatrix or Batch.Shader), draw with one Drawing.DrawAtlas. A run of sprites at full opacity keeps the drawing's alpha, as a lone such sprite does; a run of faded sprites draws between Save and Restore with the alpha set to 1, so that each sprite's Alpha replaces the drawing's, as Sprite.Alpha says. A sprite that is skewed, mirrored, scaled unevenly, tinted, blended, masked, has an active effect or filter, and a run of one, draws on its own, between Save and Restore when it skews, turns, mirrors, fades, blends, clips or shades.
//
// Consecutive sprites whose frames have a Mesh, with the default blend, no mask, no active effect or filter and the same effective ShaderPaint, draw with one Drawing.DrawVertices however they are placed or tinted, their opacity split into runs as DrawAtlas's is.
func (b *Batch) Draw(d *core.Drawing) {
	if b == nil || b.Atlas == nil || d == nil {
		return
	}
	alpha := b.alpha()
	if alpha <= 0 {
		return
	}
	drawSprites := func(d *core.Drawing) {
		sprites := b.Sprites
		sorted := true
		var prevZ int
		havePrev := false
		for _, sp := range sprites {
			if sp == nil {
				continue
			}
			if havePrev && sp.Z < prevZ {
				sorted = false
				break
			}
			prevZ = sp.Z
			havePrev = true
		}
		if !sorted {
			b.order = append(b.order[:0], sprites...)
			slices.SortStableFunc(b.order, func(x, y *Sprite) int {
				var xz, yz int
				if x != nil {
					xz = x.Z
				}
				if y != nil {
					yz = y.Z
				}
				return cmp.Compare(xz, yz)
			})
			sprites = b.order
		}
		if alpha < 1 {
			// A run points at the copies until it is flushed, so the slice holds every sprite before any is taken and never moves.
			if cap(b.fadedSprites) < len(sprites) {
				b.fadedSprites = make([]Sprite, 0, len(sprites))
			}
			b.fadedSprites = b.fadedSprites[:0]
		}
		img := b.Atlas.imageSource()
		batchReduceFlashes := b.ReduceFlashes != nil && b.ReduceFlashes()
		fxIdx := 0
		for _, s := range sprites {
			if s == nil {
				continue
			}
			if alpha < 1 {
				b.fadedSprites = append(b.fadedSprites, *s)
				s = &b.fadedSprites[len(b.fadedSprites)-1]
				s.Alpha *= alpha
			}
			if s.hidden() {
				continue
			}
			if s.Filters != nil && s.Filters.Active() {
				b.flush(d, img)
				b.recordSingleReason(BreakFilter)
				b.drawFilteredSprite(d, img, s, &fxIdx, batchReduceFlashes)
				continue
			}
			paint, effCM, useEffect, cpuCM, tintBaked := b.resolveSpriteShading(s)
			if useEffect {
				b.flush(d, img)
				b.recordSingleBreak(s)
				s.drawEffect(d, b.Atlas, img, b.nextEffectSlot(&fxIdx), &b.noiseCache, batchReduceFlashes, effCM)
				continue
			}
			if cpuCM {
				b.flush(d, img)
				b.recordSingleReason(BreakEffect)
				s.drawEffectCPU(d, b.Atlas, b.nextEffectSlot(&fxIdx), batchReduceFlashes, effCM)
				continue
			}
			if s.Frame.Mesh != nil && s.meshRunnable() {
				b.flushAtlas(d, img)
				faded := s.Alpha < 1
				if b.meshSprites > 0 {
					if paint != b.meshShader {
						b.recordShaderChange()
						b.flushMesh(d, img)
					} else if faded != b.meshFaded {
						b.recordAlphaChange()
						b.flushMesh(d, img)
					}
				}
				if b.meshSprites == 0 {
					b.meshFaded, b.meshShader = faded, paint
				}
				b.meshVerts = s.appendMesh(b.meshVerts, s.meshColor(faded, tintBaked))
				b.meshSprites++
				continue
			}
			t, ok := s.atlasForm()
			if !ok {
				b.flush(d, img)
				b.recordSingleBreak(s)
				s.drawVisibleShaded(d, img, paint, tintBaked, &b.meshVerts)
				continue
			}
			b.flushMesh(d, img)
			faded := s.Alpha < 1
			if len(b.sprites) > 0 {
				if paint != b.runShader {
					b.recordShaderChange()
					b.flushAtlas(d, img)
				} else if faded != b.faded {
					b.recordAlphaChange()
					b.flushAtlas(d, img)
				}
			}
			if len(b.sprites) == 0 {
				b.lone, b.faded, b.runShader = s, faded, paint
			}
			r := s.Frame.Rect()
			// The zero Color is opaque white, which leaves a sprite at full opacity; a faded run carries each sprite's Alpha in its Color's alpha.
			var c core.Color
			if faded {
				c = core.RGBA(0xffffff, s.Alpha)
			}
			b.sprites = append(b.sprites, core.AtlasSprite{
				Rect: core.Bounds{
					Origin: core.Point{X: core.Points(r.X), Y: core.Points(r.Y)},
					Size:   core.Size{Width: core.Points(r.W), Height: core.Points(r.H)},
				},
				Transform: t,
				Color:     c,
			})
		}
		b.flush(d, img)
		b.trimEffectPool(fxIdx)
		if !sorted {
			clear(b.order)
		}
		clear(b.fadedSprites)
	}

	draw := drawSprites
	if b.Filters != nil && b.Filters.Active() {
		draw = func(d *core.Drawing) {
			bounds := b.ContentBounds()
			if bounds.Empty() {
				return
			}
			b.Filters.Draw(d, bounds, drawSprites)
		}
	}
	if b.Mask != nil {
		DrawMasked(d, *b.Mask, draw)
		return
	}
	draw(d)
}

func (b *Batch) drawFilteredSprite(d *core.Drawing, img core.ImageSource, s *Sprite, fxIdx *int, batchReduceFlashes bool) {
	bounds := s.paddedBounds(false)
	if bounds.Empty() {
		return
	}
	inner := *s
	inner.Filters = nil
	inner.Mask = nil
	inner.Blend = core.CompositeSourceOver
	inner.Alpha = 1

	masked := s.Mask != nil && s.Mask.state() == maskActive
	offMask := masked && s.Mask.needsOffscreen()
	blended := s.Blend != core.CompositeSourceOver
	saved := (masked && !offMask) || blended || s.Alpha < 1
	if saved {
		d.Save()
	}
	if masked && !offMask {
		s.Mask.clip(d)
	}
	if blended {
		d.SetComposite(s.Blend)
	}
	if s.Alpha < 1 {
		d.SetAlpha(s.Alpha)
	}
	drawFiltered := func(dst *core.Drawing) {
		s.Filters.Draw(dst, bounds, func(off *core.Drawing) {
			paint, effCM, useEffect, cpuCM, tintBaked := b.resolveSpriteShading(&inner)
			switch {
			case useEffect:
				inner.drawEffect(off, b.Atlas, img, b.nextEffectSlot(fxIdx), &b.noiseCache, batchReduceFlashes, effCM)
			case cpuCM:
				inner.drawEffectCPU(off, b.Atlas, b.nextEffectSlot(fxIdx), batchReduceFlashes, effCM)
			default:
				inner.drawVisibleShaded(off, img, paint, tintBaked, &b.meshVerts)
			}
		})
	}
	if offMask {
		s.Mask.drawOffscreen(d, drawFiltered)
	} else {
		drawFiltered(d)
	}
	if saved {
		d.Restore()
	}
}

// untinted is opaque white, the tint that leaves a picture as it is.
var untinted = core.RGB(0xffffff)

// flush draws the runs Draw has collected and empties them.
func (b *Batch) flush(d *core.Drawing, img core.ImageSource) {
	b.flushAtlas(d, img)
	b.flushMesh(d, img)
}

// flushMesh draws the run of mesh-frame sprites Draw has collected with one DrawVertices and empties it.
func (b *Batch) flushMesh(d *core.Drawing, img core.ImageSource) {
	if b.meshSprites == 0 {
		return
	}
	if b.meshSprites == 1 {
		b.recordLone()
	} else {
		b.recordMesh(b.meshSprites)
	}
	shaded := b.meshShader != (core.ShaderPaint{})
	switch {
	case shaded:
		d.Save()
		if b.meshFaded {
			d.SetAlpha(1)
		}
		d.SetShader(b.meshShader)
		d.DrawVertices(img, b.meshVerts)
		d.ClearShader()
		d.Restore()
	case b.meshFaded:
		d.Save().SetAlpha(1).DrawVertices(img, b.meshVerts).Restore()
	default:
		d.DrawVertices(img, b.meshVerts)
	}
	b.meshVerts, b.meshSprites, b.meshShader = b.meshVerts[:0], 0, core.ShaderPaint{}
}

// flushAtlas draws the run of DrawAtlas sprites Draw has collected and empties it.
func (b *Batch) flushAtlas(d *core.Drawing, img core.ImageSource) {
	shaded := b.runShader != (core.ShaderPaint{})
	switch {
	case len(b.sprites) == 1:
		b.recordLone()
		b.lone.drawVisibleShaded(d, img, b.runShader, false, &b.meshVerts)
	case len(b.sprites) > 1 && shaded:
		b.recordAtlas(len(b.sprites))
		d.Save()
		if b.faded {
			d.SetAlpha(1)
		}
		d.SetShader(b.runShader)
		d.DrawAtlas(img, b.sprites)
		d.ClearShader()
		d.Restore()
	case len(b.sprites) > 1 && b.faded:
		b.recordAtlas(len(b.sprites))
		d.Save().SetAlpha(1).DrawAtlas(img, b.sprites).Restore()
	case len(b.sprites) > 1:
		b.recordAtlas(len(b.sprites))
		d.DrawAtlas(img, b.sprites)
	}
	b.sprites, b.lone, b.runShader = b.sprites[:0], nil, core.ShaderPaint{}
}

// tinted reports whether the sprite's Tint changes its picture: the zero color and opaque white leave it unchanged, so they draw untinted, and the zero color, though transparent black, is the one alpha-0 tint that still draws.
func (s *Sprite) tinted() bool { return s.Tint != 0 && s.Tint != untinted }

// effectActive reports whether the sprite has an active per-sprite Effect.
func (s *Sprite) effectActive() bool { return s.Effect != nil && s.Effect.Active() }

// hidden reports whether the sprite draws nothing: an empty frame, no opacity, a zero scale, a tint with no alpha, which multiplies every pixel's alpha to 0, a mask with no area, a fully dissolved effect with no custom hook, or a NaN or infinite placement, skew or alpha, which DrawAtlas would drop and DrawImageFrom would draw nowhere.
func (s *Sprite) hidden() bool {
	f := &s.Frame
	if !(f.W > 0) || !(f.H > 0) || !(s.Alpha > 0) || s.ScaleX == 0 || s.ScaleY == 0 {
		return true
	}
	if !finite(s.X) || !finite(s.Y) || !finite(s.ScaleX) || !finite(s.ScaleY) || !finite(s.Alpha) {
		return true
	}
	if s.Rotation != 0 && !finite(s.Rotation) {
		return true
	}
	if (s.SkewX != 0 && !finite(s.SkewX)) || (s.SkewY != 0 && !finite(s.SkewY)) {
		return true
	}
	if (s.OriginX != 0 && !finite(s.OriginX)) || (s.OriginY != 0 && !finite(s.OriginY)) {
		return true
	}
	if s.tinted() && s.Tint&0xff == 0 {
		return true
	}
	if s.Mask != nil && s.Mask.state() == maskEmpty {
		return true
	}
	return s.Effect != nil && s.Effect.Dissolve.fullyDissolved() && s.Effect.Custom == nil
}

// finite reports whether v is neither NaN nor infinite.
func finite(v float32) bool {
	return (math.Float32bits(v) & 0x7f800000) != 0x7f800000
}

// meshRunnable reports whether a sprite with a mesh frame can join a DrawVertices run: it has the default blend and no clip or effect of its own.
func (s *Sprite) meshRunnable() bool {
	return s.Blend == core.CompositeSourceOver && (s.Mask == nil || s.Mask.state() != maskActive) && !s.effectActive()
}

// meshColor returns the vertex color that draws the sprite's mesh with its tint, unless tintBaked says the run's shader already applies it, and with its Alpha too in a faded run, which draws at the drawing's alpha 1.
func (s *Sprite) meshColor(faded, tintBaked bool) core.Color {
	var c core.Color
	if !tintBaked && s.tinted() {
		c = s.Tint
	}
	if !faded {
		return c
	}
	if c == 0 {
		return core.RGBA(0xffffff, s.Alpha)
	}
	c = core.RGBA(uint32(c>>8), float32(c&0xff)/255*s.Alpha)
	if c == 0 {
		// The zero vertex color is opaque white; a tint faded to transparent black must stay transparent.
		return core.Transparent
	}
	return c
}

// appendMesh appends the triangles of the sprite's mesh frame, placed in the drawing and colored c, to verts. It skips triangles whose indices fall outside the mesh, which a hand-written Frame can hold.
func (s *Sprite) appendMesh(verts []core.CanvasVertex, c core.Color) []core.CanvasVertex {
	mesh := s.Frame.Mesh
	m := s.transform()
	n := min(len(mesh.Vertices), len(mesh.UV))
	for _, t := range mesh.Triangles {
		if uint(t[0]) >= uint(n) || uint(t[1]) >= uint(n) || uint(t[2]) >= uint(n) {
			continue
		}
		for _, i := range t {
			p, uv := m.TransformPoint(mesh.Vertices[i]), mesh.UV[i]
			verts = append(verts, core.CanvasVertex{
				Position: core.Point{X: core.Points(p.X), Y: core.Points(p.Y)},
				TexCoord: core.Point{X: core.Points(uv.X), Y: core.Points(uv.Y)},
				Color:    c,
			})
		}
	}
	return verts
}

// unrotate returns the transform taking a point of a Rotated frame's part of the image, in points from that part's top left, to the untrimmed frame: the part holds the picture turned a quarter turn clockwise, so its top right corner is the picture's top left.
func (f *Frame) unrotate() math2d.Affine {
	return math2d.Affine{B: -1, C: 1, Tx: f.OffsetX, Ty: f.OffsetY + f.H}
}

// atlasForm returns the transform that places the sprite's part of the image for Drawing.DrawAtlas, and false when the sprite draws on its own: a batch run only moves, turns and scales evenly with no skew, tint, blend, clip or effect of a tile's own.
func (s *Sprite) atlasForm() (core.AtlasTransform, bool) {
	if s.SkewX != 0 || s.SkewY != 0 || s.tinted() || s.Blend != core.CompositeSourceOver || (s.Mask != nil && s.Mask.state() == maskActive) || s.effectActive() {
		return core.AtlasTransform{}, false
	}
	if s.Frame.Rotated {
		m := s.transform()
		// An even scale and a turn, unmirrored, is the matrix [c -s; s c], and stays one turned back a quarter.
		if m.A != m.D || m.B != -m.C {
			return core.AtlasTransform{}, false
		}
		m = m.Mul(s.Frame.unrotate())
		return core.AtlasTransform{A: m.A, B: m.B, C: m.C, D: m.D, TX: m.Tx, TY: m.Ty}, true
	}
	if s.Rotation == 0 && !s.mirrored() {
		if s.ScaleX != s.ScaleY {
			return core.AtlasTransform{}, false
		}
		sc := s.ScaleX
		f := &s.Frame
		if s.OriginX == 0 && s.OriginY == 0 && f.OffsetX == 0 && f.OffsetY == 0 {
			return core.AtlasTransform{A: sc, D: sc, TX: s.X, TY: s.Y}, true
		}
		return core.AtlasTransform{
			A:  sc,
			D:  sc,
			TX: (sc*(-s.OriginX) + s.X) + sc*f.OffsetX,
			TY: (sc*(-s.OriginY) + s.Y) + sc*f.OffsetY,
		}, true
	}
	m := s.transform()
	// An even scale and a turn, unmirrored, is the matrix [c -s; s c].
	if m.A != m.D || m.B != -m.C {
		return core.AtlasTransform{}, false
	}
	f := &s.Frame
	return core.AtlasTransform{A: m.A, B: m.B, C: -m.B, D: m.A, TX: m.Tx + m.A*f.OffsetX + m.C*f.OffsetY, TY: m.Ty + m.B*f.OffsetX + m.D*f.OffsetY}, true
}

// draw draws the sprite on its own, building a mesh frame's triangles in verts, which it leaves empty.
func (s *Sprite) draw(d *core.Drawing, img core.ImageSource, verts *[]core.CanvasVertex) {
	if s.hidden() {
		return
	}
	s.drawVisible(d, img, verts)
}

// drawVisible draws the sprite, which is not hidden, on its own, building a mesh frame's triangles in verts, which it leaves empty.
func (s *Sprite) drawVisible(d *core.Drawing, img core.ImageSource, verts *[]core.CanvasVertex) {
	s.drawVisibleShaded(d, img, core.ShaderPaint{}, false, verts)
}

// drawVisibleShaded draws the sprite, which is not hidden, on its own with paint, building a mesh frame's triangles in verts, which it leaves empty. tintBaked says paint already applies the sprite's Tint.
func (s *Sprite) drawVisibleShaded(d *core.Drawing, img core.ImageSource, paint core.ShaderPaint, tintBaked bool, verts *[]core.CanvasVertex) {
	f := &s.Frame
	tinted := !tintBaked && s.tinted()
	masked := s.Mask != nil && s.Mask.state() == maskActive
	offMask := masked && s.Mask.needsOffscreen()
	blended := s.Blend != core.CompositeSourceOver
	shaded := paint != (core.ShaderPaint{})
	if f.Mesh != nil {
		*verts = s.appendMesh((*verts)[:0], s.meshColor(false, tintBaked))
		if offMask {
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
				if shaded {
					md.Save()
					md.SetShader(paint)
				}
				md.DrawVertices(img, *verts)
				if shaded {
					md.ClearShader()
					md.Restore()
				}
			})
			if outerSaved {
				d.Restore()
			}
			*verts = (*verts)[:0]
			return
		}
		saved := s.Alpha < 1 || blended || masked || shaded
		if saved {
			d.Save()
		}
		if masked {
			s.Mask.clip(d)
		}
		if blended {
			d.SetComposite(s.Blend)
		}
		if s.Alpha < 1 {
			d.SetAlpha(s.Alpha)
		}
		if shaded {
			d.SetShader(paint)
		}
		d.DrawVertices(img, *verts)
		if shaded {
			d.ClearShader()
		}
		if saved {
			d.Restore()
		}
		*verts = (*verts)[:0]
		return
	}
	m := s.transform()

	// Unturned and unmirrored, the frame's rectangle is only moved and scaled, and draws with no transform.
	plain := m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0 && !f.Rotated
	x, y, w, h := f.OffsetX, f.OffsetY, f.W, f.H
	sw, sh := f.W, f.H
	switch {
	case plain:
		x, y, w, h = m.Tx+m.A*f.OffsetX, m.Ty+m.D*f.OffsetY, m.A*f.W, m.D*f.H
	case f.Rotated:
		// The stored part is H wide and W high; turning it back a quarter puts it over the picture's box.
		m = m.Mul(f.unrotate())
		x, y, w, h = 0, 0, f.H, f.W
		sw, sh = f.H, f.W
	}
	drawImage := func(dd *core.Drawing) {
		if !plain {
			dd.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
		}
		if tinted {
			dd.DrawTintedImageFrom(img, s.Tint, f.X, f.Y, sw, sh, x, y, w, h)
		} else {
			dd.DrawImageFrom(img, f.X, f.Y, sw, sh, x, y, w, h)
		}
	}

	if offMask {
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
			innerSaved := !plain || shaded
			if innerSaved {
				md.Save()
			}
			if shaded {
				md.SetShader(paint)
			}
			drawImage(md)
			if shaded {
				md.ClearShader()
			}
			if innerSaved {
				md.Restore()
			}
		})
		if outerSaved {
			d.Restore()
		}
		return
	}

	saved := !plain || s.Alpha < 1 || blended || masked || shaded

	if saved {
		d.Save()
	}
	if masked {
		s.Mask.clip(d)
	}
	if blended {
		d.SetComposite(s.Blend)
	}
	if s.Alpha < 1 {
		d.SetAlpha(s.Alpha)
	}
	if shaded {
		d.SetShader(paint)
	}
	drawImage(d)
	if shaded {
		d.ClearShader()
	}
	if saved {
		d.Restore()
	}
}
