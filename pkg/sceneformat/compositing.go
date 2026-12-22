package sceneformat

import (
	"fmt"
	"math"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// Top-4-bit offscreen ID prefixes reserved for pkg/sceneformat compositing,
	// strictly disjoint from core.OffscreenImage (0), pkg/sprite (1<<60),
	// pkg/postfx (1<<61), pkg/lights2d (1<<62), pkg/scene DrawLit ((1<<62)|(1<<60)),
	// pkg/sceneformat DrawLayersLit ((1<<62)|(1<<61)), pkg/scene Transition
	// ((1<<62)|(1<<61)|(1<<60)), pkg/scene CanvasGroup (1<<63), and
	// pkg/scene BackBufferCopy ((1<<63)|(1<<60)).
	builtSceneCanvasGroupOffscreenBase uint64 = (1 << 63) | (1 << 61)
	builtSceneBackBufferOffscreenBase  uint64 = (1 << 63) | (1 << 61) | (1 << 60)

	builtSceneOffscreenLowMask uint64 = (uint64(1) << 60) - 1
	maxCompositingDim                 = 4096
	maxCompositingPixels              = 1 << 24
	maxCompositingPadding             = 256
	maxCompositingScale               = 4.0
	minCompositingScale               = 0.0625
	maxCompositingNestDepth           = 8
)

var (
	nextBuiltCanvasGroupOffID  atomic.Uint64
	nextBuiltCanvasGroupOffVer atomic.Uint64
	nextBuiltBackBufferOffID   atomic.Uint64
	nextBuiltBackBufferOffVer  atomic.Uint64
)

func allocBuiltOffscreenID(prefix uint64, counter *atomic.Uint64) uint64 {
	n := counter.Add(1) & builtSceneOffscreenLowMask
	if n == 0 {
		n = counter.Add(1) & builtSceneOffscreenLowMask
	}
	return prefix | n
}

// CanvasGroupBlend selects how a CanvasGroup composites onto its parent drawing.
type CanvasGroupBlend string

const (
	// CanvasGroupBlendSourceOver composites normally with alpha blending (default).
	CanvasGroupBlendSourceOver CanvasGroupBlend = "sourceOver"
	// CanvasGroupBlendLighter composites additively (core.CompositeLighter).
	CanvasGroupBlendLighter CanvasGroupBlend = "lighter"
	// CanvasGroupBlendMultiply multiplies source and destination colors (core.CompositeMultiply).
	CanvasGroupBlendMultiply CanvasGroupBlend = "multiply"
	// CanvasGroupBlendScreen composites with screen blending (core.CompositeScreen).
	CanvasGroupBlendScreen CanvasGroupBlend = "screen"
	// CanvasGroupBlendOverlay composites with overlay blending (core.CompositeOverlay).
	CanvasGroupBlendOverlay CanvasGroupBlend = "overlay"
	// CanvasGroupBlendDarken keeps the darker color component (core.CompositeDarken).
	CanvasGroupBlendDarken CanvasGroupBlend = "darken"
	// CanvasGroupBlendLighten keeps the lighter color component (core.CompositeLighten).
	CanvasGroupBlendLighten CanvasGroupBlend = "lighten"
	// CanvasGroupBlendCopy replaces destination pixels with source pixels (core.CompositeCopy).
	CanvasGroupBlendCopy CanvasGroupBlend = "copy"
)

// CanvasGroupDoc configures isolated offscreen subtree compositing on an ObjectDoc
// (and optional retained CacheAsTexture baking). The object and all of its
// descendants render at full internal opacity into a bounded offscreen surface
// before compositing once with Alpha, Tint, and Blend.
type CanvasGroupDoc struct {
	// Alpha is the composited group's opacity in [0, 1]; nil defaults to 1.
	Alpha *float32 `yaml:"alpha,omitempty" schema:"minimum=0,maximum=1"`
	// Tint is an optional hex color ("#rrggbb" or "#rrggbbaa") multiplying the composited group.
	Tint string `yaml:"tint,omitempty"`
	// Blend selects how the composited group mixes with pixels beneath it: "sourceOver" (default), "lighter", "multiply", "screen", "overlay", "darken", "lighten", or "copy".
	Blend CanvasGroupBlend `yaml:"blend,omitempty" schema:"enum=sourceOver|lighter|multiply|screen|overlay|darken|lighten|copy"`
	// Bounds optionally fixes the capture rectangle in layer coordinates; nil auto-computes from the subtree's bounds.
	Bounds *BoundsDoc `yaml:"bounds,omitempty"`
	// Padding expands capture bounds on all four sides in points, in [0, 256].
	Padding float32 `yaml:"padding,omitempty" schema:"minimum=0,maximum=256"`
	// Scale sets the backing pixel scale (pixels per point) in (0, 4]; nil defaults to 1.
	Scale *float32 `yaml:"scale,omitempty" schema:"exclusiveMinimum=0,maximum=4"`
	// CacheAsTexture retains the rendered subtree in a cached offscreen texture across frames until BuiltObject.InvalidateCache or BuiltScene.InvalidateCaches is called.
	CacheAsTexture bool `yaml:"cacheAsTexture,omitempty"`
}

// Clone returns a deep copy of g, or nil when g is nil.
func (g *CanvasGroupDoc) Clone() *CanvasGroupDoc {
	if g == nil {
		return nil
	}
	out := *g
	if g.Alpha != nil {
		a := *g.Alpha
		out.Alpha = &a
	}
	if g.Bounds != nil {
		b := *g.Bounds
		out.Bounds = &b
	}
	if g.Scale != nil {
		s := *g.Scale
		out.Scale = &s
	}
	return &out
}

// EffectiveAlpha returns g.Alpha, defaulting to 1 when nil.
func (g *CanvasGroupDoc) EffectiveAlpha() float32 {
	if g == nil || g.Alpha == nil {
		return 1
	}
	return *g.Alpha
}

// EffectiveScale returns g.Scale, defaulting to 1 when nil.
func (g *CanvasGroupDoc) EffectiveScale() float32 {
	if g == nil || g.Scale == nil {
		return 1
	}
	return *g.Scale
}

// EffectiveBlend returns the core.CompositeOp configured by g, defaulting to core.CompositeSourceOver.
func (g *CanvasGroupDoc) EffectiveBlend() core.CompositeOp {
	if g == nil {
		return core.CompositeSourceOver
	}
	switch g.Blend {
	case CanvasGroupBlendLighter:
		return core.CompositeLighter
	case CanvasGroupBlendMultiply:
		return core.CompositeMultiply
	case CanvasGroupBlendScreen:
		return core.CompositeScreen
	case CanvasGroupBlendOverlay:
		return core.CompositeOverlay
	case CanvasGroupBlendDarken:
		return core.CompositeDarken
	case CanvasGroupBlendLighten:
		return core.CompositeLighten
	case CanvasGroupBlendCopy:
		return core.CompositeCopy
	default:
		return core.CompositeSourceOver
	}
}

// BackBufferCopyMode selects what region an ObjectDoc.BackBufferCopy captures mid-frame.
type BackBufferCopyMode string

const (
	// BackBufferCopyDisabled disables capturing (no-op pass-through).
	BackBufferCopyDisabled BackBufferCopyMode = "disabled"
	// BackBufferCopyRect captures the explicit Rect in canvas/view coordinates.
	BackBufferCopyRect BackBufferCopyMode = "rect"
	// BackBufferCopyViewport captures the full virtual viewport (or prior drawing bounds when unsized).
	BackBufferCopyViewport BackBufferCopyMode = "viewport"
)

// BackBufferCopyDoc configures a mid-frame back-buffer snapshot at an object's Z position.
// Everything drawn before this object in the current frame is captured into a reusable
// offscreen canvas, blitted back seamlessly, and exposed via BuiltObject.BackBufferImage()
// and BuiltScene.BackBufferImage(objectID) to subsequent shader hooks in the same frame.
type BackBufferCopyDoc struct {
	// Mode selects what region to capture: "viewport" (default when empty), "rect", or "disabled".
	Mode BackBufferCopyMode `yaml:"mode,omitempty" schema:"enum=disabled|rect|viewport"`
	// Rect is the capture rectangle in canvas/view coordinates when Mode is "rect".
	Rect *BoundsDoc `yaml:"rect,omitempty"`
	// Padding expands capture bounds on all four sides in points, in [0, 256].
	Padding float32 `yaml:"padding,omitempty" schema:"minimum=0,maximum=256"`
	// Scale sets the backing pixel scale (pixels per point) in (0, 4]; nil defaults to 1.
	Scale *float32 `yaml:"scale,omitempty" schema:"exclusiveMinimum=0,maximum=4"`
}

// Clone returns a deep copy of b, or nil when b is nil.
func (b *BackBufferCopyDoc) Clone() *BackBufferCopyDoc {
	if b == nil {
		return nil
	}
	out := *b
	if b.Rect != nil {
		r := *b.Rect
		out.Rect = &r
	}
	if b.Scale != nil {
		s := *b.Scale
		out.Scale = &s
	}
	return &out
}

// EffectiveMode returns b.Mode, defaulting to BackBufferCopyViewport when empty.
func (b *BackBufferCopyDoc) EffectiveMode() BackBufferCopyMode {
	if b == nil || b.Mode == "" {
		return BackBufferCopyViewport
	}
	return b.Mode
}

// EffectiveScale returns b.Scale, defaulting to 1 when nil.
func (b *BackBufferCopyDoc) EffectiveScale() float32 {
	if b == nil || b.Scale == nil {
		return 1
	}
	return *b.Scale
}

func validateCanvasGroupDoc(path []string, where string, g *CanvasGroupDoc) error {
	if g == nil {
		return nil
	}
	if g.Alpha != nil {
		if !isFinite(*g.Alpha) || *g.Alpha < 0 || *g.Alpha > 1 {
			return fieldErr(at(path, "alpha"), "sceneformat: %s canvasGroup alpha %v must be in [0, 1]", where, *g.Alpha)
		}
	}
	if g.Tint != "" {
		if _, err := parseHexColor(g.Tint); err != nil {
			return fieldErr(at(path, "tint"), "sceneformat: %s canvasGroup tint %w", where, err)
		}
	}
	switch g.Blend {
	case "", CanvasGroupBlendSourceOver, CanvasGroupBlendLighter, CanvasGroupBlendMultiply,
		CanvasGroupBlendScreen, CanvasGroupBlendOverlay, CanvasGroupBlendDarken,
		CanvasGroupBlendLighten, CanvasGroupBlendCopy:
	default:
		return fieldErr(at(path, "blend"), "sceneformat: %s canvasGroup blend %q is invalid", where, g.Blend)
	}
	if g.Bounds != nil {
		if err := validateBoundsRect(at(path, "bounds"), where+" canvasGroup bounds", g.Bounds); err != nil {
			return err
		}
	}
	if !isFinite(g.Padding) || g.Padding < 0 || g.Padding > maxCompositingPadding {
		return fieldErr(at(path, "padding"), "sceneformat: %s canvasGroup padding %v must be in [0, %d]", where, g.Padding, maxCompositingPadding)
	}
	if g.Scale != nil {
		if !isFinite(*g.Scale) || *g.Scale <= 0 || *g.Scale > maxCompositingScale {
			return fieldErr(at(path, "scale"), "sceneformat: %s canvasGroup scale %v must be in (0, %v]", where, *g.Scale, maxCompositingScale)
		}
	}
	return nil
}

func validateBackBufferCopyDoc(path []string, where string, b *BackBufferCopyDoc) error {
	if b == nil {
		return nil
	}
	switch b.Mode {
	case "", BackBufferCopyDisabled, BackBufferCopyRect, BackBufferCopyViewport:
	default:
		return fieldErr(at(path, "mode"), "sceneformat: %s backBufferCopy mode %q is invalid (want %q, %q, or %q)", where, b.Mode, BackBufferCopyDisabled, BackBufferCopyRect, BackBufferCopyViewport)
	}
	if b.EffectiveMode() == BackBufferCopyRect && b.Rect == nil {
		return fieldErr(at(path, "rect"), "sceneformat: %s backBufferCopy mode %q requires rect", where, BackBufferCopyRect)
	}
	if b.Rect != nil {
		if err := validateBoundsRect(at(path, "rect"), where+" backBufferCopy rect", b.Rect); err != nil {
			return err
		}
	}
	if !isFinite(b.Padding) || b.Padding < 0 || b.Padding > maxCompositingPadding {
		return fieldErr(at(path, "padding"), "sceneformat: %s backBufferCopy padding %v must be in [0, %d]", where, b.Padding, maxCompositingPadding)
	}
	if b.Scale != nil {
		if !isFinite(*b.Scale) || *b.Scale <= 0 || *b.Scale > maxCompositingScale {
			return fieldErr(at(path, "scale"), "sceneformat: %s backBufferCopy scale %v must be in (0, %v]", where, *b.Scale, maxCompositingScale)
		}
	}
	return nil
}

func validateBoundsRect(path []string, where string, b *BoundsDoc) error {
	if !isFinite(b.X) || !isFinite(b.Y) {
		return fieldErr(path, "sceneformat: %s has non-finite origin", where)
	}
	if !isFinite(b.Width) || b.Width <= 0 {
		return fieldErr(at(path, "width"), "sceneformat: %s width %v must be positive and finite", where, b.Width)
	}
	if !isFinite(b.Height) || b.Height <= 0 {
		return fieldErr(at(path, "height"), "sceneformat: %s height %v must be positive and finite", where, b.Height)
	}
	return nil
}

// --- Runtime retained texture cache & compositing helpers ---

type retainedTextureCache struct {
	dirty         bool
	hasCache      bool
	offImg        *core.OffscreenImage
	offID         uint64
	cachedOff     *core.OffscreenCanvas
	lastScope     *core.Scope
	lastX, lastY  float32
	lastW, lastH  float32
	lastScale     float32
	lastReqScale  float32
	lastCullMask  uint32
	lastLightPart objectLightFilter
	pendingX      float32
	pendingY      float32
	pendingDrawFn func(dst *core.Drawing)
}

func (c *retainedTextureCache) invalidate() {
	if c == nil {
		return
	}
	c.dirty = true
	if c.offImg != nil && !c.offImg.Released() {
		c.offImg.Invalidate()
	}
}

func (c *retainedTextureCache) release() {
	if c == nil {
		return
	}
	if c.offImg != nil {
		c.offImg.Release()
		c.offImg = nil
	}
	c.cachedOff = nil
	c.hasCache = false
	c.dirty = true
	c.lastScope = nil
}

func (c *retainedTextureCache) record(offDraw *core.Drawing) {
	if c.pendingX != 0 || c.pendingY != 0 {
		offDraw.Translate(-c.pendingX, -c.pendingY)
	}
	if c.pendingDrawFn != nil {
		c.pendingDrawFn(offDraw)
	}
}

func (c *retainedTextureCache) acquire(
	scope *core.Scope,
	x0, y0, w, h, reqScale, effScale float32,
	cullMask uint32,
	lightFilter objectLightFilter,
	drawFn func(dst *core.Drawing),
) core.ImageSource {
	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	scopeChanged := c.lastScope != scope
	metaChanged := c.dirty || !c.hasCache || scopeChanged ||
		c.lastX != x0 || c.lastY != y0 || c.lastW != w || c.lastH != h ||
		c.lastScale != effScale || c.lastReqScale != reqScale ||
		c.lastCullMask != cullMask || c.lastLightPart != lightFilter
	if c.offImg != nil && c.offImg.Released() {
		metaChanged = true
	}

	c.pendingX, c.pendingY = x0, y0
	c.pendingDrawFn = drawFn
	defer func() { c.pendingDrawFn = nil }()

	var src core.ImageSource
	if scope != nil {
		imgScale := float64(effScale)
		if reqScale <= 0 {
			imgScale = 0
		}
		if c.offImg == nil || c.offImg.Released() || scopeChanged {
			if c.offImg != nil {
				c.offImg.Release()
				c.offImg = nil
			}
			c.cachedOff = nil
			scope.Run(func() {
				c.offImg = scope.NewOffscreenImage(capSize, imgScale, c.record)
			})
		} else {
			c.offImg.Resize(capSize, imgScale)
			if metaChanged {
				c.offImg.Invalidate()
			}
		}
		src = c.offImg.Source()
	} else {
		if c.offImg != nil {
			c.offImg.Release()
			c.offImg = nil
		}
		if metaChanged || c.cachedOff == nil {
			if c.offID == 0 {
				c.offID = allocBuiltOffscreenID(builtSceneCanvasGroupOffscreenBase, &nextBuiltCanvasGroupOffID)
			}
			ver := nextBuiltCanvasGroupOffVer.Add(1)
			offDraw := core.NewDrawing(nil)
			c.record(offDraw)
			c.cachedOff = &core.OffscreenCanvas{
				ID:      c.offID,
				Version: ver,
				Size:    capSize,
				Scale:   effScale,
				Drawing: offDraw,
			}
		}
		src = core.ImageSource{
			Offscreen: c.cachedOff,
			Size:      c.cachedOff.Size,
			Version:   c.cachedOff.Version,
		}
	}

	c.dirty = false
	c.hasCache = true
	c.lastScope = scope
	c.lastX, c.lastY, c.lastW, c.lastH = x0, y0, w, h
	c.lastScale = effScale
	c.lastReqScale = reqScale
	c.lastCullMask = cullMask
	c.lastLightPart = lightFilter
	return src
}

func sanitizeBuiltCompositingRect(r math2d.Rect, pad, scale float32) (x0, y0, w, h, effScale float32, ok bool) {
	if !isFinite(r.X) || !isFinite(r.Y) || !isFinite(r.W) || !isFinite(r.H) || !(r.W > 0) || !(r.H > 0) {
		return 0, 0, 0, 0, 1, false
	}
	p := float64(pad)
	if !(p > 0) || math.IsInf(p, 0) {
		p = 0
	} else if p > maxCompositingPadding {
		p = maxCompositingPadding
	}
	fx0 := math.Floor(float64(r.X) - p)
	fy0 := math.Floor(float64(r.Y) - p)
	fx1 := math.Ceil(float64(r.X) + float64(r.W) + p)
	fy1 := math.Ceil(float64(r.Y) + float64(r.H) + p)
	if !isFinite64(fx0) || !isFinite64(fy0) || !isFinite64(fx1) || !isFinite64(fy1) {
		return 0, 0, 0, 0, 1, false
	}
	fw := fx1 - fx0
	fh := fy1 - fy0
	if !(fw > 0) || !(fh > 0) || !isFinite64(fw) || !isFinite64(fh) {
		return 0, 0, 0, 0, 1, false
	}
	if fw > maxCompositingDim {
		fw = maxCompositingDim
	}
	if fh > maxCompositingDim {
		fh = maxCompositingDim
	}
	s := float64(scale)
	if !(s > 0) || math.IsInf(s, 0) {
		s = 1
	} else if s < minCompositingScale {
		s = minCompositingScale
	} else if s > maxCompositingScale {
		s = maxCompositingScale
	}
	pw := math.Ceil(fw * s)
	ph := math.Ceil(fh * s)
	if pw*ph > maxCompositingPixels {
		s *= math.Sqrt(float64(maxCompositingPixels) / (pw * ph))
		if s < minCompositingScale {
			s = minCompositingScale
		}
		for math.Ceil(fw*s)*math.Ceil(fh*s) > maxCompositingPixels && s > 1e-4 {
			s *= 0.9
		}
	}
	if math.Ceil(fw*s) < 1 || math.Ceil(fh*s) < 1 {
		return 0, 0, 0, 0, 1, false
	}
	x0, y0, w, h, effScale = float32(fx0), float32(fy0), float32(fw), float32(fh), float32(s)
	if !isFinite(x0) || !isFinite(y0) || !isFinite(w) || !isFinite(h) || !(w > 0) || !(h > 0) {
		return 0, 0, 0, 0, 1, false
	}
	return x0, y0, w, h, effScale, true
}

func compositeBuiltOffscreen(
	d *core.Drawing,
	src core.ImageSource,
	x, y, w, h float32,
	tintRGB core.Color,
	alpha float32,
	tinted bool,
	blend core.CompositeOp,
	cm *sprite.ColorMatrix,
	shader *core.ShaderPaint,
) {
	if d == nil || src.Empty() || !(w > 0) || !(h > 0) {
		return
	}
	var activeShader core.ShaderPaint
	useShader := false
	if shader != nil && *shader != (core.ShaderPaint{}) {
		activeShader = *shader
		useShader = true
	} else if cm != nil && *cm != sprite.IdentityColorMatrix() {
		if paint, err := cm.Paint(); err == nil && paint != (core.ShaderPaint{}) {
			activeShader = paint
			useShader = true
		}
	}
	needsSave := blend != core.CompositeSourceOver || alpha < 1 || useShader
	if needsSave {
		d.Save()
		if blend != core.CompositeSourceOver {
			d.SetComposite(blend)
		}
		if alpha < 1 {
			d.SetAlpha(alpha)
		}
		if useShader {
			d.SetShader(activeShader)
		}
	}
	if tinted {
		d.DrawTintedImageIn(src, tintRGB, x, y, w, h)
	} else {
		d.DrawImageIn(src, x, y, w, h)
	}
	if needsSave {
		d.Restore()
	}
}

// --- Public runtime methods on BuiltObject, BuiltLayer, BuiltScene ---

// InvalidateCache marks bo's retained CacheAsTexture offscreen surface dirty so
// the next Draw re-records its CanvasGroup subtree.
func (bo *BuiltObject) InvalidateCache() {
	if bo == nil || bo.cgCache == nil {
		return
	}
	bo.cgCache.invalidate()
}

// ReleaseCache releases bo's retained CacheAsTexture offscreen image if any.
// Safe to call multiple times.
func (bo *BuiltObject) ReleaseCache() {
	if bo == nil || bo.cgCache == nil {
		return
	}
	bo.cgCache.release()
}

// BackBufferImage returns the core.ImageSource captured by bo's BackBufferCopy
// during the most recent BuiltScene.Draw, or an empty ImageSource if none.
func (bo *BuiltObject) BackBufferImage() core.ImageSource {
	if bo == nil {
		return core.ImageSource{}
	}
	return bo.backBufferImage
}

// BackBufferBounds returns the canvas/view capture rectangle corresponding to
// BackBufferImage().
func (bo *BuiltObject) BackBufferBounds() core.Bounds {
	if bo == nil {
		return core.Bounds{}
	}
	return bo.backBufferBounds
}

// InvalidateCache marks l's retained CacheAsTexture surface dirty so the next Draw re-bakes it.
func (l *BuiltLayer) InvalidateCache() {
	if l == nil || l.texCache == nil {
		return
	}
	l.texCache.invalidate()
}

// ReleaseCache releases l's retained CacheAsTexture offscreen image if any.
// Safe to call multiple times.
func (l *BuiltLayer) ReleaseCache() {
	if l == nil || l.texCache == nil {
		return
	}
	l.texCache.release()
}

// BackBufferImage returns the core.ImageSource captured by objectID's
// BackBufferCopy during the most recent Draw, or an empty ImageSource if absent.
func (s *BuiltScene) BackBufferImage(objectID string) core.ImageSource {
	if s == nil {
		return core.ImageSource{}
	}
	return s.Objects[objectID].BackBufferImage()
}

// BackBufferBounds returns the canvas/view capture rectangle for objectID's BackBufferCopy.
func (s *BuiltScene) BackBufferBounds(objectID string) core.Bounds {
	if s == nil {
		return core.Bounds{}
	}
	return s.Objects[objectID].BackBufferBounds()
}

// SetObjectDraw attaches or clears a custom 2D draw hook invoked at objectID's Z
// position during BuiltScene.Draw (for example, a Kage DrawShader reading a
// preceding object's BackBufferImage). Passing nil removes the hook.
func (s *BuiltScene) SetObjectDraw(objectID string, fn func(d *core.Drawing)) {
	if s == nil || objectID == "" {
		return
	}
	bo := s.Objects[objectID]
	if bo == nil || bo.isDead() {
		return
	}
	hadHook := bo.customDraw != nil
	bo.customDraw = fn
	if hadHook == (fn != nil) {
		return
	}
	// Find enclosing CanvasGroup ancestor if any, otherwise the containing BuiltLayer.
	if cgOwner := bo.enclosingCanvasGroup(); cgOwner != nil {
		if fn != nil {
			z := 0
			if bo.Doc != nil {
				z = bo.Doc.Z
			}
			cgOwner.cgDrawables = append(cgOwner.cgDrawables, layerDrawable{z: z, customDraw: bo})
		} else {
			cgOwner.cgDrawables = removeCustomDrawable(cgOwner.cgDrawables, bo)
		}
		_, _, _, _, _, _, cgOwner.cgDrawItems = groupLayerDrawables(cgOwner.cgDrawables)
		cgOwner.InvalidateCache()
		return
	}
	layer := s.Layer(bo.Layer)
	if layer == nil {
		return
	}
	if fn != nil {
		z := 0
		if bo.Doc != nil {
			z = bo.Doc.Z
		}
		layer.insertDrawable(layerDrawable{z: z, customDraw: bo})
	} else {
		layer.drawables = removeCustomDrawable(layer.drawables, bo)
		layer.rebuildDrawablesFromSlice()
	}
	layer.InvalidateCache()
}

func removeCustomDrawable(drs []layerDrawable, bo *BuiltObject) []layerDrawable {
	kept := drs[:0]
	for _, dr := range drs {
		if dr.customDraw == bo {
			continue
		}
		kept = append(kept, dr)
	}
	if len(kept) < len(drs) {
		clear(drs[len(kept):])
	}
	return kept
}

func (bo *BuiltObject) enclosingCanvasGroup() *BuiltObject {
	if bo == nil {
		return nil
	}
	if bo.hasCanvasGroup() {
		return bo
	}
	for p := bo.Parent; p != nil; p = p.Parent {
		if p.hasCanvasGroup() {
			return p
		}
	}
	return nil
}

func (bo *BuiltObject) hasCanvasGroup() bool {
	return bo != nil && (bo.CanvasGroup != nil || (bo.Doc != nil && bo.Doc.CanvasGroup != nil))
}

func (bo *BuiltObject) effectiveCanvasGroup() *CanvasGroupDoc {
	if bo == nil {
		return nil
	}
	if bo.CanvasGroup != nil {
		return bo.CanvasGroup
	}
	if bo.Doc != nil {
		return bo.Doc.CanvasGroup
	}
	return nil
}

func (bo *BuiltObject) effectiveBackBufferCopy() *BackBufferCopyDoc {
	if bo == nil {
		return nil
	}
	if bo.BackBufferCopy != nil {
		return bo.BackBufferCopy
	}
	if bo.Doc != nil {
		return bo.Doc.BackBufferCopy
	}
	return nil
}

func (bo *BuiltObject) backBufferActive() bool {
	if bo == nil || !bo.Active() || !bo.WorldVisible {
		return false
	}
	bbc := bo.effectiveBackBufferCopy()
	return bbc != nil && bbc.EffectiveMode() != BackBufferCopyDisabled
}

// InvalidateCaches marks every CacheAsTexture layer and CanvasGroup object in s dirty.
func (s *BuiltScene) InvalidateCaches() {
	if s == nil {
		return
	}
	for _, l := range s.Layers {
		if l != nil {
			l.InvalidateCache()
		}
	}
	for _, bo := range s.Objects {
		if bo != nil {
			bo.InvalidateCache()
		}
	}
}

// Close releases all retained CacheAsTexture offscreen images held by s's layers
// and objects. Safe to call multiple times.
func (s *BuiltScene) Close() {
	if s == nil {
		return
	}
	for _, l := range s.Layers {
		if l != nil {
			l.ReleaseCache()
		}
	}
	for _, bo := range s.Objects {
		if bo != nil {
			bo.ReleaseCache()
		}
	}
}

// --- CanvasGroup subtree bounds and drawing ---

func (bo *BuiltObject) ensureCanvasGroupSlot(depth int) uint64 {
	for len(bo.cgSlots) <= depth {
		bo.cgSlots = append(bo.cgSlots, allocBuiltOffscreenID(builtSceneCanvasGroupOffscreenBase, &nextBuiltCanvasGroupOffID))
	}
	return bo.cgSlots[depth]
}

func (bo *BuiltObject) drawCanvasGroup(
	d *core.Drawing,
	sceneScope *core.Scope,
	cullMask uint32,
	lightFilter objectLightFilter,
	outerTintRGB core.Color,
	outerAlpha float32,
	outerTinted bool,
) {
	if bo == nil || d == nil || !bo.Active() || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) {
		return
	}
	cg := bo.effectiveCanvasGroup()
	if cg == nil {
		return
	}

	// Combine outer (scene/layer) modulate with this CanvasGroup's own composite alpha & tint ONCE.
	var outerMod core.Color
	if outerTinted {
		outerMod = outerTintRGB
	}
	tintRGB, alpha, tinted, hidden := combineSceneLayerModulate(outerMod, bo.cgModulate, bo.cgAlpha*outerAlpha)
	if hidden {
		return
	}

	depth := bo.cgDepth
	if depth >= maxCompositingNestDepth {
		drawBuiltItems(d, bo.cgDrawItems, sceneScope, cullMask, lightFilter, 0, 1, false)
		return
	}
	bo.cgDepth = depth + 1
	defer func() { bo.cgDepth = depth }()

	scope := bo.CacheScope
	if scope == nil {
		scope = sceneScope
	}

	reqScale := float32(0)
	if cg.Scale != nil {
		reqScale = *cg.Scale
	}

	var x0, y0, w, h, effScale float32
	var probe *core.Drawing
	if cg.CacheAsTexture && cg.Bounds == nil && bo.cgCache != nil &&
		!bo.cgCache.dirty && bo.cgCache.hasCache && bo.cgCache.lastScope == scope &&
		bo.cgCache.lastReqScale == reqScale && bo.cgCache.lastCullMask == cullMask &&
		bo.cgCache.lastLightPart == lightFilter &&
		(bo.cgCache.offImg == nil || !bo.cgCache.offImg.Released()) {
		x0, y0, w, h, effScale = bo.cgCache.lastX, bo.cgCache.lastY, bo.cgCache.lastW, bo.cgCache.lastH, bo.cgCache.lastScale
	} else {
		var rawRect math2d.Rect
		hasRect := false
		if cg.Bounds != nil {
			rawRect = math2d.Rect{X: cg.Bounds.X, Y: cg.Bounds.Y, W: cg.Bounds.Width, H: cg.Bounds.Height}
			hasRect = rawRect.W > 0 && rawRect.H > 0
		} else {
			probe = core.NewDrawing(nil)
			drawBuiltItems(probe, bo.cgDrawItems, sceneScope, cullMask, lightFilter, 0, 1, false)
			rawRect, hasRect = builtDrawingOpBounds(probe)
		}
		if !hasRect {
			return
		}
		var ok bool
		x0, y0, w, h, effScale, ok = sanitizeBuiltCompositingRect(rawRect, cg.Padding, cg.EffectiveScale())
		if !ok {
			return
		}
	}

	recordSubtree := func(offDraw *core.Drawing) {
		if probe != nil && builtCanReplayDrawing(probe) {
			builtReplayDrawing(offDraw, probe)
			return
		}
		drawBuiltItems(offDraw, bo.cgDrawItems, sceneScope, cullMask, lightFilter, 0, 1, false)
	}

	var src core.ImageSource
	if cg.CacheAsTexture {
		if bo.cgCache == nil {
			bo.cgCache = &retainedTextureCache{dirty: true}
		}
		src = bo.cgCache.acquire(scope, x0, y0, w, h, reqScale, effScale, cullMask, lightFilter, recordSubtree)
	} else {
		slotID := bo.ensureCanvasGroupSlot(depth)
		ver := nextBuiltCanvasGroupOffVer.Add(1)
		offDraw := core.NewDrawing(nil)
		if x0 != 0 || y0 != 0 {
			offDraw.Translate(-x0, -y0)
		}
		recordSubtree(offDraw)
		capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
		off := &core.OffscreenCanvas{
			ID:      slotID,
			Version: ver,
			Size:    capSize,
			Scale:   effScale,
			Drawing: offDraw,
		}
		src = core.ImageSource{
			Offscreen: off,
			Size:      capSize,
			Version:   ver,
		}
	}

	compositeBuiltOffscreen(d, src, x0, y0, w, h, tintRGB, alpha, tinted, cg.EffectiveBlend(), bo.CanvasGroupColorMatrix, bo.CanvasGroupShader)
}

// builtDrawingOpBounds estimates the bounding box of recorded 2D ops in d.
func builtDrawingOpBounds(d *core.Drawing) (math2d.Rect, bool) {
	if d == nil || len(d.Ops) == 0 {
		return math2d.Rect{}, false
	}
	cur := math2d.Identity()
	var stack []math2d.Affine
	var union math2d.Rect
	has := false
	add := func(r math2d.Rect) {
		if r.W <= 0 || r.H <= 0 || !isFinite(r.X) || !isFinite(r.Y) || !isFinite(r.W) || !isFinite(r.H) {
			return
		}
		tr := cur.TransformRect(r)
		if tr.Empty() || !isFinite(tr.X) || !isFinite(tr.Y) || !isFinite(tr.W) || !isFinite(tr.H) {
			return
		}
		if !has {
			union = tr
			has = true
		} else {
			union = union.Union(tr)
		}
	}
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawSave:
			stack = append(stack, cur)
		case core.DrawRestore:
			if n := len(stack); n > 0 {
				cur = stack[n-1]
				stack = stack[:n-1]
			}
		case core.DrawTranslate:
			cur = cur.Mul(math2d.Translate(op.X, op.Y))
		case core.DrawScale:
			cur = cur.Mul(math2d.Scale(op.X, op.Y))
		case core.DrawRotate:
			cur = cur.Mul(math2d.Rotate(op.A))
		case core.DrawTransform:
			cur = cur.Mul(math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y})
		case core.DrawSetTransform:
			cur = math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y}
		case core.DrawRect, core.DrawRoundRect, core.DrawShader:
			add(math2d.Rect{X: op.X, Y: op.Y, W: op.W, H: op.H})
		case core.DrawImage:
			w, h := op.W, op.H
			if w == 0 && h == 0 {
				if img := d.Image(op); img != nil {
					w, h = float32(img.Size.Width), float32(img.Size.Height)
					if (w <= 0 || h <= 0) && img.Pixels != nil {
						w, h = float32(img.Pixels.Rect.Dx()), float32(img.Pixels.Rect.Dy())
					}
				}
			}
			add(math2d.Rect{X: op.X, Y: op.Y, W: w, H: h})
		case core.DrawVertices:
			if op.W > 0 && op.H > 0 {
				add(math2d.Rect{X: op.X, Y: op.Y, W: op.W, H: op.H})
			} else if verts := d.MeshVertices(op); len(verts) > 0 {
				var minX, minY, maxX, maxY float32
				vHas := false
				for _, v := range verts {
					vx, vy := float32(v.Position.X), float32(v.Position.Y)
					if !isFinite(vx) || !isFinite(vy) {
						continue
					}
					if !vHas {
						minX, maxX = vx, vx
						minY, maxY = vy, vy
						vHas = true
					} else {
						minX = min(minX, vx)
						minY = min(minY, vy)
						maxX = max(maxX, vx)
						maxY = max(maxY, vy)
					}
				}
				if vHas {
					add(math2d.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY})
				}
			}
		case core.DrawAtlas:
			for _, sp := range d.AtlasSprites(op) {
				t := sp.Transform
				m := math2d.Affine{A: t.A, B: t.B, C: t.C, D: t.D, Tx: t.TX, Ty: t.TY}
				add(m.TransformRect(math2d.Rect{W: float32(sp.Rect.Size.Width), H: float32(sp.Rect.Size.Height)}))
			}
		}
	}
	return union, has
}

func builtCanReplayDrawing(src *core.Drawing) bool {
	if src == nil || len(src.Slots) > 0 || len(src.ViewPaints) > 0 || len(src.Nodes) > 0 {
		return false
	}
	for i := range src.Ops {
		op := &src.Ops[i]
		if op.Kind == core.DrawFillText || op.Kind == core.DrawStrokeText {
			return false
		}
		if op.Kind != core.DrawShader && op.Shader != (core.ShaderPaint{}) {
			return false
		}
	}
	return true
}

func builtReplayDrawing(dst, src *core.Drawing) {
	if dst == nil || src == nil || len(src.Ops) == 0 {
		return
	}
	imgBase := int32(len(dst.Images))
	if len(src.Images) > 0 {
		dst.Images = append(dst.Images, src.Images...)
	}
	spriteBase := int32(len(dst.Sprites))
	if len(src.Sprites) > 0 {
		dst.Sprites = append(dst.Sprites, src.Sprites...)
	}
	vertBase := int32(len(dst.Vertices))
	if len(src.Vertices) > 0 {
		dst.Vertices = append(dst.Vertices, src.Vertices...)
	}
	for i := range src.Ops {
		op := src.Ops[i]
		if op.Kind == core.DrawShader {
			dst.DrawShader(op.Shader, op.X, op.Y, op.W, op.H)
			continue
		}
		if op.ImageIndex > 0 {
			op.ImageIndex += imgBase
		}
		if op.SpriteLen > 0 {
			op.SpriteStart += spriteBase
		}
		if op.VertexLen > 0 {
			op.VertexStart += vertBase
		}
		dst.Ops = append(dst.Ops, op)
	}
}

func (l *BuiltLayer) drawCachedOrIsolated(
	d *core.Drawing,
	view *tilemap.Camera,
	sceneScope *core.Scope,
	sceneMod core.Color,
	cullMask uint32,
	lightFilter objectLightFilter,
) bool {
	if !l.CacheAsTexture && !l.Isolate {
		return false
	}
	tintRGB, alpha, tinted, hidden := combineSceneLayerModulate(sceneMod, l.Tint, l.effectiveOpacity())
	if hidden {
		return true
	}

	if l.CacheAsTexture {
		if l.texCache == nil {
			l.texCache = &retainedTextureCache{dirty: true}
		}
		scope := l.CacheScope
		if scope == nil {
			scope = sceneScope
		}
		var x0, y0, w, h, effScale float32
		var probe *core.Drawing
		if !l.texCache.dirty && l.texCache.hasCache && l.texCache.lastScope == scope &&
			l.texCache.lastCullMask == cullMask && l.texCache.lastLightPart == lightFilter &&
			(l.texCache.offImg == nil || !l.texCache.offImg.Released()) {
			x0, y0, w, h, effScale = l.texCache.lastX, l.texCache.lastY, l.texCache.lastW, l.texCache.lastH, l.texCache.lastScale
		} else {
			probe = core.NewDrawing(nil)
			l.drawUnmodulatedContent(probe, nil, sceneScope, cullMask, lightFilter)
			rawRect, ok := builtDrawingOpBounds(probe)
			if !ok {
				return true
			}
			x0, y0, w, h, effScale, ok = sanitizeBuiltCompositingRect(rawRect, 0, 1)
			if !ok {
				return true
			}
		}
		src := l.texCache.acquire(scope, x0, y0, w, h, 0, effScale, cullMask, lightFilter, func(offDraw *core.Drawing) {
			if probe != nil && builtCanReplayDrawing(probe) {
				builtReplayDrawing(offDraw, probe)
				return
			}
			l.drawUnmodulatedContent(offDraw, nil, sceneScope, cullMask, lightFilter)
		})
		compositeBuiltOffscreen(d, src, x0, y0, w, h, tintRGB, alpha, tinted, core.CompositeSourceOver, nil, nil)
		return true
	}

	// Isolate (per-frame offscreen compositing without retained caching).
	probe := core.NewDrawing(nil)
	l.drawUnmodulatedContent(probe, view, sceneScope, cullMask, lightFilter)
	rawRect, ok := builtDrawingOpBounds(probe)
	if !ok {
		return true
	}
	x0, y0, w, h, effScale, ok := sanitizeBuiltCompositingRect(rawRect, 0, 1)
	if !ok {
		return true
	}
	if l.isolateOffID == 0 {
		l.isolateOffID = allocBuiltOffscreenID(builtSceneCanvasGroupOffscreenBase, &nextBuiltCanvasGroupOffID)
	}
	ver := nextBuiltCanvasGroupOffVer.Add(1)
	offDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		offDraw.Translate(-x0, -y0)
	}
	if builtCanReplayDrawing(probe) {
		builtReplayDrawing(offDraw, probe)
	} else {
		l.drawUnmodulatedContent(offDraw, view, sceneScope, cullMask, lightFilter)
	}
	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	off := &core.OffscreenCanvas{
		ID:      l.isolateOffID,
		Version: ver,
		Size:    capSize,
		Scale:   effScale,
		Drawing: offDraw,
	}
	src := core.ImageSource{
		Offscreen: off,
		Size:      capSize,
		Version:   ver,
	}
	compositeBuiltOffscreen(d, src, x0, y0, w, h, tintRGB, alpha, tinted, core.CompositeSourceOver, nil, nil)
	return true
}

// --- Mid-frame BackBufferCopy for BuiltScene ---

func (bo *BuiltObject) ensureBackBufferCapID(useIdx int) uint64 {
	for len(bo.bbcCapSlots) <= useIdx {
		bo.bbcCapSlots = append(bo.bbcCapSlots, allocBuiltOffscreenID(builtSceneBackBufferOffscreenBase, &nextBuiltBackBufferOffID))
	}
	return bo.bbcCapSlots[useIdx]
}

func (bo *BuiltObject) ensureBackBufferPassID(useIdx int) uint64 {
	for len(bo.bbcPassSlots) <= useIdx {
		bo.bbcPassSlots = append(bo.bbcPassSlots, allocBuiltOffscreenID(builtSceneBackBufferOffscreenBase, &nextBuiltBackBufferOffID))
	}
	return bo.bbcPassSlots[useIdx]
}

func (l *BuiltLayer) countActiveBackBufferCopies(cullMask uint32) int {
	if l == nil || !l.Visible || !visibilityMatches(l.VisibilityLayers, cullMask) {
		return 0
	}
	n := 0
	for _, it := range l.drawItems {
		if it.backBuffer != nil && it.backBuffer.backBufferActive() && visibilityMatches(it.backBuffer.VisibilityLayers, cullMask) {
			n++
		}
	}
	return n
}

func (bo *BuiltObject) finalizeBackBufferSegment(
	finalTarget *core.Drawing,
	curBuf *core.Drawing,
	vw, vh float32,
	useIdx int,
	hasMore bool,
) *core.Drawing {
	bbc := bo.effectiveBackBufferCopy()
	hasViewport := isFinite(vw) && isFinite(vh) && vw > 0 && vh > 0
	mode := bbc.EffectiveMode()
	scale := bbc.EffectiveScale()
	pad := bbc.Padding

	var rawRect math2d.Rect
	hasRect := false
	isFullViewport := false

	switch mode {
	case BackBufferCopyViewport:
		if hasViewport {
			rawRect = math2d.Rect{W: vw, H: vh}
			hasRect = true
			isFullViewport = true
		} else if dr, ok := builtDrawingOpBounds(curBuf); ok {
			rawRect = dr
			hasRect = true
			isFullViewport = true
		}
	case BackBufferCopyRect:
		if bbc.Rect != nil {
			rawRect = math2d.Rect{X: bbc.Rect.X, Y: bbc.Rect.Y, W: bbc.Rect.Width, H: bbc.Rect.Height}
			hasRect = rawRect.W > 0 && rawRect.H > 0
		}
	}

	if !hasRect {
		bo.backBufferImage = core.ImageSource{}
		bo.backBufferBounds = core.Bounds{}
		if !hasMore {
			builtReplayOrBlitFallback(finalTarget, curBuf, vw, vh, bo.ensureBackBufferPassID(useIdx))
			return finalTarget
		}
		return curBuf
	}

	x0, y0, w, h, effScale, ok := sanitizeBuiltCompositingRect(rawRect, pad, scale)
	if !ok {
		bo.backBufferImage = core.ImageSource{}
		bo.backBufferBounds = core.Bounds{}
		if !hasMore {
			builtReplayOrBlitFallback(finalTarget, curBuf, vw, vh, bo.ensureBackBufferPassID(useIdx))
			return finalTarget
		}
		return curBuf
	}

	ver := nextBuiltBackBufferOffVer.Add(1)
	capID := bo.ensureBackBufferCapID(useIdx)
	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	capBounds := core.Bounds{
		Origin: core.Point{X: core.Points(x0), Y: core.Points(y0)},
		Size:   capSize,
	}

	if isFullViewport {
		var capDraw *core.Drawing
		if x0 == 0 && y0 == 0 {
			capDraw = curBuf
		} else {
			capDraw = core.NewDrawing(nil)
			capDraw.Translate(-x0, -y0)
			if builtCanReplayDrawing(curBuf) {
				builtReplayDrawing(capDraw, curBuf)
			} else {
				passID := bo.ensureBackBufferPassID(useIdx)
				passW, passH := x0+w, y0+h
				if passW > 0 && passH > 0 {
					passSize := core.Size{Width: core.Points(passW), Height: core.Points(passH)}
					passOff := &core.OffscreenCanvas{ID: passID, Version: ver, Size: passSize, Scale: effScale, Drawing: curBuf}
					capDraw.DrawImageIn(core.ImageSource{Offscreen: passOff, Size: passSize, Version: ver}, 0, 0, passW, passH)
				}
			}
		}
		off := &core.OffscreenCanvas{
			ID:      capID,
			Version: ver,
			Size:    capSize,
			Scale:   effScale,
			Drawing: capDraw,
		}
		src := core.ImageSource{Offscreen: off, Size: capSize, Version: ver}
		bo.backBufferImage = src
		bo.backBufferBounds = capBounds
		if bo.OnBackBufferCapture != nil {
			bo.OnBackBufferCapture(src, capBounds)
		}
		if hasMore {
			nextBuf := core.NewDrawing(nil)
			nextBuf.DrawImageIn(src, x0, y0, w, h)
			return nextBuf
		}
		finalTarget.Save()
		finalTarget.SetComposite(core.CompositeSourceOver)
		finalTarget.DrawImageIn(src, x0, y0, w, h)
		finalTarget.Restore()
		return finalTarget
	}

	// BackBufferCopyRect: preserve pixels outside (x0, y0, w, h) cleanly without double-blending.
	if hasViewport {
		vx0, vy0, vfw, vfh, vScale, vok := sanitizeBuiltCompositingRect(math2d.Rect{W: vw, H: vh}, 0, effScale)
		if vok {
			passID := bo.ensureBackBufferPassID(useIdx)
			passSize := core.Size{Width: core.Points(vfw), Height: core.Points(vfh)}
			passOff := &core.OffscreenCanvas{ID: passID, Version: ver, Size: passSize, Scale: vScale, Drawing: curBuf}
			passSrc := core.ImageSource{Offscreen: passOff, Size: passSize, Version: ver}

			rectDraw := core.NewDrawing(nil)
			if x0 != 0 || y0 != 0 {
				rectDraw.Translate(-x0, -y0)
			}
			rectDraw.DrawImageIn(passSrc, vx0, vy0, vfw, vfh)
			rectOff := &core.OffscreenCanvas{ID: capID, Version: ver, Size: capSize, Scale: effScale, Drawing: rectDraw}
			src := core.ImageSource{Offscreen: rectOff, Size: capSize, Version: ver}
			bo.backBufferImage = src
			bo.backBufferBounds = capBounds
			if bo.OnBackBufferCapture != nil {
				bo.OnBackBufferCapture(src, capBounds)
			}
			if hasMore {
				nextBuf := core.NewDrawing(nil)
				nextBuf.DrawImageIn(passSrc, vx0, vy0, vfw, vfh)
				return nextBuf
			}
			finalTarget.Save()
			finalTarget.SetComposite(core.CompositeSourceOver)
			finalTarget.DrawImageIn(passSrc, vx0, vy0, vfw, vfh)
			finalTarget.Restore()
			return finalTarget
		}
	}

	if builtCanReplayDrawing(curBuf) {
		rectDraw := core.NewDrawing(nil)
		if x0 != 0 || y0 != 0 {
			rectDraw.Translate(-x0, -y0)
		}
		builtReplayDrawing(rectDraw, curBuf)
		rectOff := &core.OffscreenCanvas{ID: capID, Version: ver, Size: capSize, Scale: effScale, Drawing: rectDraw}
		src := core.ImageSource{Offscreen: rectOff, Size: capSize, Version: ver}
		bo.backBufferImage = src
		bo.backBufferBounds = capBounds
		if bo.OnBackBufferCapture != nil {
			bo.OnBackBufferCapture(src, capBounds)
		}
		if hasMore {
			return curBuf
		}
		builtReplayDrawing(finalTarget, curBuf)
		return finalTarget
	}

	passRect := math2d.Rect{X: x0, Y: y0, W: w, H: h}
	if dr, ok := builtDrawingOpBounds(curBuf); ok {
		passRect = passRect.Union(dr)
	}
	px0, py0, pw, ph, pScale, pok := sanitizeBuiltCompositingRect(passRect, 0, effScale)
	if !pok {
		bo.backBufferImage = core.ImageSource{}
		bo.backBufferBounds = core.Bounds{}
		return finalTarget
	}
	passID := bo.ensureBackBufferPassID(useIdx)
	passW, passH := max(pw, px0+pw), max(ph, py0+ph)
	passSize := core.Size{Width: core.Points(passW), Height: core.Points(passH)}
	passOff := &core.OffscreenCanvas{ID: passID, Version: ver, Size: passSize, Scale: pScale, Drawing: curBuf}
	passSrc := core.ImageSource{Offscreen: passOff, Size: passSize, Version: ver}
	rectDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		rectDraw.Translate(-x0, -y0)
	}
	rectDraw.DrawImageIn(passSrc, 0, 0, passW, passH)
	rectOff := &core.OffscreenCanvas{ID: capID, Version: ver, Size: capSize, Scale: effScale, Drawing: rectDraw}
	src := core.ImageSource{Offscreen: rectOff, Size: capSize, Version: ver}
	bo.backBufferImage = src
	bo.backBufferBounds = capBounds
	if bo.OnBackBufferCapture != nil {
		bo.OnBackBufferCapture(src, capBounds)
	}
	if hasMore {
		nextBuf := core.NewDrawing(nil)
		nextBuf.DrawImageIn(passSrc, 0, 0, passW, passH)
		return nextBuf
	}
	finalTarget.Save()
	finalTarget.SetComposite(core.CompositeSourceOver)
	finalTarget.DrawImageIn(passSrc, 0, 0, passW, passH)
	finalTarget.Restore()
	return finalTarget
}

func builtReplayOrBlitFallback(dst, src *core.Drawing, vw, vh float32, passID uint64) {
	if dst == nil || src == nil || len(src.Ops) == 0 {
		return
	}
	if builtCanReplayDrawing(src) {
		builtReplayDrawing(dst, src)
		return
	}
	w, h := vw, vh
	if !(w > 0 && h > 0) {
		if dr, ok := builtDrawingOpBounds(src); ok {
			w, h = dr.X+dr.W, dr.Y+dr.H
		}
	}
	if !(w > 0 && h > 0) {
		return
	}
	ver := nextBuiltBackBufferOffVer.Add(1)
	sz := core.Size{Width: core.Points(w), Height: core.Points(h)}
	off := &core.OffscreenCanvas{ID: passID, Version: ver, Size: sz, Scale: 1, Drawing: src}
	dst.DrawImageIn(core.ImageSource{Offscreen: off, Size: sz, Version: ver}, 0, 0, w, h)
}

func (s *BuiltScene) drawWithBackBufferCopies(
	d *core.Drawing,
	vw, vh float32,
	totalCopies int,
	drawOneLayer func(dst *core.Drawing, layer *BuiltLayer, filter objectLightFilter),
) {
	curBuf := core.NewDrawing(nil)
	if s.HasBackground && vw > 0 && vh > 0 {
		curBuf.Save().SetFillColor(s.BackgroundColor).FillRect(0, 0, vw, vh).Restore()
	}
	remaining := totalCopies
	bbcUses := make(map[*BuiltObject]int, totalCopies)

	for _, layer := range s.Layers {
		if !layer.Visible || !visibilityMatches(layer.VisibilityLayers, s.CullMask) {
			continue
		}
		if layer.countActiveBackBufferCopies(s.CullMask) == 0 {
			drawOneLayer(curBuf, layer, lightFilterAll)
			continue
		}
		curBuf = s.drawBuiltLayerSegmentedBackBuffer(curBuf, d, vw, vh, layer, &remaining, bbcUses)
	}
}

func (s *BuiltScene) drawBuiltLayerSegmentedBackBuffer(
	curBuf *core.Drawing,
	finalTarget *core.Drawing,
	vw, vh float32,
	layer *BuiltLayer,
	remaining *int,
	bbcUses map[*BuiltObject]int,
) *core.Drawing {
	scale := layer.effectiveScale()
	if !isFinite(scale) || scale == 0 || !isFinite(layer.Rotation) {
		return curBuf
	}
	tintRGB, alpha, tinted, hidden := combineSceneLayerModulate(s.Modulate, layer.Tint, layer.effectiveOpacity())
	if hidden {
		return curBuf
	}
	modActive := tinted || alpha < 1
	view := s.tileView(layer.Space, vw, vh)

	applyLayerXform := func(dst *core.Drawing, drawContent func(*core.Drawing)) {
		if layer.Space == SpaceWorld && s.Camera != nil {
			cam := s.Camera
			zoom := cam.EffectiveZoom()
			cx, cy := vw/2, vh/2
			camX, camY := clampCamera(cam.X, cam.Y, vw, vh, zoom, cam.Bounds)
			pcamX, pcamY := camX*layer.ParallaxX-layer.OffsetX, camY*layer.ParallaxY-layer.OffsetY
			dst.Save()
			if zoom == 1 && cam.Rotation == 0 {
				if cx-pcamX != 0 || cy-pcamY != 0 {
					dst.Translate(cx-pcamX, cy-pcamY)
				}
			} else {
				if cx != 0 || cy != 0 {
					dst.Translate(cx, cy)
				}
				if zoom != 1 {
					dst.Scale(zoom, zoom)
				}
				if cam.Rotation != 0 {
					dst.Rotate(-cam.Rotation)
				}
				if pcamX != 0 || pcamY != 0 {
					dst.Translate(-pcamX, -pcamY)
				}
			}
			if layer.Rotation != 0 {
				dst.Rotate(layer.Rotation)
			}
			if scale != 1 {
				dst.Scale(scale, scale)
			}
			drawContent(dst)
			dst.Restore()
			return
		}
		hasXform := layer.OffsetX != 0 || layer.OffsetY != 0 || layer.Rotation != 0 || scale != 1
		if hasXform {
			dst.Save()
			if layer.OffsetX != 0 || layer.OffsetY != 0 {
				dst.Translate(layer.OffsetX, layer.OffsetY)
			}
			if layer.Rotation != 0 {
				dst.Rotate(layer.Rotation)
			}
			if scale != 1 {
				dst.Scale(scale, scale)
			}
		}
		drawContent(dst)
		if hasXform {
			dst.Restore()
		}
	}

	// Draw tilemap/map first (beneath all objects).
	if layer.Tilemap != nil || layer.Map != nil {
		applyLayerXform(curBuf, func(dst *core.Drawing) {
			if layer.Tilemap != nil {
				if !modActive {
					layer.Tilemap.Draw(dst)
				} else {
					drawBatchWithModulate(layer.Tilemap, dst, tintRGB, alpha, tinted)
				}
			}
			if layer.Map != nil {
				if !modActive {
					layer.Map.Draw(dst, view)
				} else {
					drawTilemapWithModulate(layer.Map, dst, view, tintRGB, alpha, tinted)
				}
			}
		})
	}

	segStart := 0
	for i := range layer.drawItems {
		bo := layer.drawItems[i].backBuffer
		if bo == nil || !bo.backBufferActive() || !visibilityMatches(bo.VisibilityLayers, s.CullMask) {
			continue
		}
		if segStart < i {
			slice := layer.drawItems[segStart:i]
			applyLayerXform(curBuf, func(dst *core.Drawing) {
				drawBuiltItems(dst, slice, s.CacheScope, s.CullMask, lightFilterAll, tintRGB, alpha, tinted)
			})
		}
		*remaining--
		useIdx := bbcUses[bo]
		bbcUses[bo] = useIdx + 1
		curBuf = bo.finalizeBackBufferSegment(finalTarget, curBuf, vw, vh, useIdx, *remaining > 0)
		segStart = i + 1
	}
	if segStart < len(layer.drawItems) {
		slice := layer.drawItems[segStart:]
		applyLayerXform(curBuf, func(dst *core.Drawing) {
			drawBuiltItems(dst, slice, s.CacheScope, s.CullMask, lightFilterAll, tintRGB, alpha, tinted)
		})
	}
	return curBuf
}

// Compile-time guard to keep fmt imported if diagnostics are adjusted.
var _ = fmt.Sprintf
