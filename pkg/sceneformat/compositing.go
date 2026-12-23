package sceneformat

import (
	"math"
	"slices"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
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
	lastDrawFn    func(dst *core.Drawing)
}

func builtNextTargetSlot(d *core.Drawing, lastTarget **core.Drawing, lastOps *int, uses *int) int {
	if *lastTarget == d && len(d.Ops) > *lastOps {
		slot := *uses
		*uses = slot + 1
		*lastOps = len(d.Ops)
		return slot
	}
	*lastTarget = d
	*uses = 1
	*lastOps = len(d.Ops)
	return 0
}

func builtScopePixelRatio(scope *core.Scope) float32 {
	if scope == nil {
		return 1
	}
	dpr := float32(1)
	scope.Run(func() {
		if env := scope.Env(); env != nil {
			if r := env.PixelRatio(); isFinite(r) && r > 0 {
				dpr = r
			}
		}
	})
	return dpr
}

func builtShiftDrawing(src *core.Drawing, dx, dy float32) (*core.Drawing, bool) {
	if src == nil {
		return nil, false
	}
	if dx == 0 && dy == 0 {
		return src, true
	}
	if len(src.Slots) > 0 || len(src.ViewPaints) > 0 {
		return nil, false
	}
	shifted := *src
	ops := make([]core.DrawOp, len(src.Ops)+1)
	ops[0] = core.DrawOp{Kind: core.DrawTranslate, X: dx, Y: dy}
	copy(ops[1:], src.Ops)
	shifted.Ops = ops
	return &shifted, true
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
	c.pendingDrawFn = nil
	c.lastDrawFn = nil
}

func (c *retainedTextureCache) record(offDraw *core.Drawing) {
	if c.pendingX != 0 || c.pendingY != 0 {
		offDraw.Translate(-c.pendingX, -c.pendingY)
	}
	fn := c.pendingDrawFn
	if fn == nil {
		fn = c.lastDrawFn
	}
	if fn != nil {
		fn(offDraw)
	}
}

func (c *retainedTextureCache) acquire(
	scope *core.Scope,
	x0, y0, w, h, reqScale, effScale, dpr float32,
	cullMask uint32,
	lightFilter objectLightFilter,
	drawFn func(dst *core.Drawing),
	fallbackDrawFn func(dst *core.Drawing),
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
	if fallbackDrawFn != nil {
		c.lastDrawFn = fallbackDrawFn
	} else {
		c.lastDrawFn = drawFn
	}
	defer func() { c.pendingDrawFn = nil }()

	var src core.ImageSource
	if scope != nil {
		imgScale := float64(effScale)
		if reqScale <= 0 && effScale >= dpr-1e-4 {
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
		if cgOwner := bo.enclosingCanvasGroup(); cgOwner != nil {
			cgOwner.InvalidateCache()
		}
		if layer := s.Layer(bo.Layer); layer != nil {
			layer.InvalidateCache()
		}
		return
	}
	if bo.clipActiveBuilt {
		if fn != nil {
			bo.insertClipSelfDrawable(layerDrawable{z: bo.WorldZ, customDraw: bo})
		} else {
			bo.clipSelfDrawables = removeCustomDrawable(bo.clipSelfDrawables, bo)
			_, _, _, _, _, _, _, bo.clipSelfItems = groupLayerDrawables(bo.clipSelfDrawables)
		}
		if cgOwner := bo.enclosingCanvasGroup(); cgOwner != nil {
			cgOwner.InvalidateCache()
		}
		if layer := s.Layer(bo.Layer); layer != nil {
			layer.InvalidateCache()
		}
		return
	}
	if clipOwner := bo.Parent.enclosingClipChildren(); clipOwner != nil {
		if fn != nil {
			clipOwner.insertClipChildDrawable(layerDrawable{z: bo.WorldZ, customDraw: bo})
		} else {
			clipOwner.clipChildDrawables = removeCustomDrawable(clipOwner.clipChildDrawables, bo)
			_, _, _, _, _, _, _, clipOwner.clipChildItems = groupLayerDrawables(clipOwner.clipChildDrawables)
		}
		if cgOwner := bo.enclosingCanvasGroup(); cgOwner != nil {
			cgOwner.InvalidateCache()
		}
		if layer := s.Layer(bo.Layer); layer != nil {
			layer.InvalidateCache()
		}
		return
	}
	// Find enclosing CanvasGroup ancestor if any, otherwise the containing BuiltLayer.
	if cgOwner := bo.enclosingCanvasGroup(); cgOwner != nil {
		if fn != nil {
			cgOwner.insertCanvasGroupDrawable(layerDrawable{z: bo.WorldZ, customDraw: bo})
		} else {
			cgOwner.cgDrawables = removeCustomDrawable(cgOwner.cgDrawables, bo)
			_, _, _, _, _, _, _, cgOwner.cgDrawItems = groupLayerDrawables(cgOwner.cgDrawables)
		}
		cgOwner.InvalidateCache()
		if layer := s.Layer(bo.Layer); layer != nil {
			layer.InvalidateCache()
		}
		return
	}
	layer := s.Layer(bo.Layer)
	if layer == nil {
		return
	}
	if fn != nil {
		layer.insertDrawable(layerDrawable{z: bo.WorldZ, customDraw: bo})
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

func (bo *BuiltObject) effectiveClipChildren() ClipChildrenMode {
	if bo == nil || !bo.clipActiveBuilt {
		return ClipChildrenDisabled
	}
	if bo.ClipChildren != "" {
		return bo.ClipChildren
	}
	if bo.Doc != nil && bo.Doc.ClipChildren != "" {
		return bo.Doc.ClipChildren
	}
	return ClipChildrenDisabled
}

func (bo *BuiltObject) hasClipChildren() bool {
	m := bo.effectiveClipChildren()
	return m == ClipChildrenOnly || m == ClipChildrenAndDraw
}

func (bo *BuiltObject) enclosingClipChildren() *BuiltObject {
	for p := bo; p != nil; p = p.Parent {
		if p.clipActiveBuilt {
			return p
		}
	}
	return nil
}

func (bo *BuiltObject) insertClipSelfDrawable(dr layerDrawable) {
	if bo == nil {
		return
	}
	bo.clipSelfDrawables = insertSortedDrawable(bo.clipSelfDrawables, dr)
	_, _, _, _, _, _, _, bo.clipSelfItems = groupLayerDrawables(bo.clipSelfDrawables)
}

func (bo *BuiltObject) insertClipChildDrawable(dr layerDrawable) {
	if bo == nil {
		return
	}
	if owner := dr.owner(); owner != nil && owner != bo {
		owner.clipOwner = bo
	}
	bo.clipChildDrawables = insertSortedDrawable(bo.clipChildDrawables, dr)
	_, _, _, _, _, _, _, bo.clipChildItems = groupLayerDrawables(bo.clipChildDrawables)
}

func (bo *BuiltObject) removeClipChildDrawable(target *BuiltObject) {
	if bo == nil || target == nil || len(bo.clipChildDrawables) == 0 {
		return
	}
	kept := bo.clipChildDrawables[:0]
	for _, dr := range bo.clipChildDrawables {
		if dr.owner() == target {
			continue
		}
		kept = append(kept, dr)
	}
	if len(kept) < len(bo.clipChildDrawables) {
		clear(bo.clipChildDrawables[len(kept):])
		bo.clipChildDrawables = kept
		_, _, _, _, _, _, _, bo.clipChildItems = groupLayerDrawables(bo.clipChildDrawables)
	}
}

func insertSortedDrawable(list []layerDrawable, dr layerDrawable) []layerDrawable {
	n := len(list)
	if n == 0 || dr.z >= list[n-1].z {
		return append(list, dr)
	}
	idx := n
	for i := 0; i < n; i++ {
		if list[i].z > dr.z {
			idx = i
			break
		}
	}
	list = append(list, layerDrawable{})
	copy(list[idx+1:], list[idx:])
	list[idx] = dr
	return list
}

func (bo *BuiltObject) ensureClipMaskSlot(idx int) uint64 {
	for len(bo.clipMaskSlots) <= idx {
		bo.clipMaskSlots = append(bo.clipMaskSlots, allocBuiltOffscreenID(builtSceneCanvasGroupOffscreenBase, &nextBuiltCanvasGroupOffID))
	}
	return bo.clipMaskSlots[idx]
}

func (bo *BuiltObject) ensureClipChildSlot(idx int) uint64 {
	for len(bo.clipChildSlots) <= idx {
		bo.clipChildSlots = append(bo.clipChildSlots, allocBuiltOffscreenID(builtSceneCanvasGroupOffscreenBase, &nextBuiltCanvasGroupOffID))
	}
	return bo.clipChildSlots[idx]
}

func builtDrawingTransformScale(d *core.Drawing) float32 {
	if d == nil || len(d.Ops) == 0 {
		return 1
	}
	cur := math2d.Identity()
	var stack []math2d.Affine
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
		}
	}
	sx := math.Hypot(float64(cur.A), float64(cur.B))
	sy := math.Hypot(float64(cur.C), float64(cur.D))
	s := max(sx, sy)
	if !isFinite64(s) || s <= 1 {
		return 1
	}
	if s > maxCompositingScale {
		return maxCompositingScale
	}
	return float32(s)
}

// pushMaskSilhouetteAppearance temporarily factors out inherited WorldAlpha and
// inheritedModulate alpha and resets Blend to SourceOver on bo's own drawables so
// the ClipChildren silhouette mask captures bo's true shape/texture alpha (including
// SelfModulate, Doc.Tint, and Material.Opacity) without double-multiplying inherited
// parent opacity onto descendants.
func (bo *BuiltObject) pushMaskSilhouetteAppearance() func() {
	savedWorldAlpha := bo.WorldAlpha
	inheritedAlpha := savedWorldAlpha * (float32(bo.inheritedModulate&0xff) / 255)
	invAlpha := float32(1)
	if inheritedAlpha > 0 && inheritedAlpha < 1 {
		invAlpha = 1 / inheritedAlpha
	}
	bo.WorldAlpha = 1

	savedMat := bo.Material
	if savedMat != nil && savedMat.BlendOp() != core.CompositeSourceOver {
		matCopy := *savedMat
		matCopy.Blend = ""
		bo.Material = &matCopy
	}

	var spAlpha float32
	var spBlend core.CompositeOp
	if bo.Sprite != nil {
		spAlpha, spBlend = bo.Sprite.Alpha, bo.Sprite.Blend
		bo.Sprite.Alpha = clamp01f32(spAlpha * invAlpha)
		bo.Sprite.Blend = core.CompositeSourceOver
	}
	var lineBlend core.CompositeOp
	if bo.Line != nil {
		lineBlend = bo.Line.Blend
		bo.Line.Blend = core.CompositeSourceOver
	}
	var polyBlend core.CompositeOp
	if bo.Polygon != nil {
		polyBlend = bo.Polygon.Blend
		bo.Polygon.Blend = core.CompositeSourceOver
	}
	var tsAlpha float32
	var tsBlend core.CompositeOp
	if bo.TilingSprite != nil {
		tsAlpha, tsBlend = bo.TilingSprite.Alpha, bo.TilingSprite.Blend
		bo.TilingSprite.Alpha = clamp01f32(tsAlpha * invAlpha)
		bo.TilingSprite.Blend = core.CompositeSourceOver
	}
	var nsAlpha float32
	var nsBlend core.CompositeOp
	if bo.NineSlice != nil {
		nsAlpha, nsBlend = bo.NineSlice.EffectiveAlpha(), bo.NineSlice.Blend
		bo.NineSlice.SetAlpha(clamp01f32(nsAlpha * invAlpha))
		bo.NineSlice.Blend = core.CompositeSourceOver
	}
	var gAlpha float32
	var gBlend core.CompositeOp
	if bo.Graphics != nil {
		gAlpha, gBlend = bo.Graphics.Alpha, bo.Graphics.Blend
		bo.Graphics.Alpha = clamp01f32(gAlpha * invAlpha)
		bo.Graphics.Blend = core.CompositeSourceOver
	}
	var skAlpha float32
	if bo.Skeleton != nil {
		skAlpha = bo.Skeleton.Alpha
		bo.Skeleton.Alpha = clamp01f32(skAlpha * invAlpha)
	}
	var emTint core.Color
	if bo.Emitter != nil {
		emTint = bo.Emitter.Tint
		if emTint != 0 && invAlpha != 1 {
			a := float32(emTint&0xff) / 255
			ai := uint32(math.Round(float64(clamp01f32(a*invAlpha) * 255)))
			c := core.Color(uint32(emTint&0xffffff00) | ai)
			if c == opaqueWhite {
				bo.Emitter.Tint = 0
			} else {
				bo.Emitter.Tint = c
			}
		}
	}
	return func() {
		bo.WorldAlpha = savedWorldAlpha
		bo.Material = savedMat
		if bo.Sprite != nil {
			bo.Sprite.Alpha, bo.Sprite.Blend = spAlpha, spBlend
		}
		if bo.Line != nil {
			bo.Line.Blend = lineBlend
		}
		if bo.Polygon != nil {
			bo.Polygon.Blend = polyBlend
		}
		if bo.TilingSprite != nil {
			bo.TilingSprite.Alpha, bo.TilingSprite.Blend = tsAlpha, tsBlend
		}
		if bo.NineSlice != nil {
			bo.NineSlice.SetAlpha(nsAlpha)
			bo.NineSlice.Blend = nsBlend
		}
		if bo.Graphics != nil {
			bo.Graphics.Alpha, bo.Graphics.Blend = gAlpha, gBlend
		}
		if bo.Skeleton != nil {
			bo.Skeleton.Alpha = skAlpha
		}
		if bo.Emitter != nil {
			bo.Emitter.Tint = emTint
		}
	}
}

func (bo *BuiltObject) drawClipChildren(
	d *core.Drawing,
	sceneScope *core.Scope,
	cullMask uint32,
	lightFilter objectLightFilter,
	outerTintRGB core.Color,
	outerAlpha float32,
	outerTinted bool,
) {
	if bo == nil || d == nil || !bo.Active() || !bo.WorldVisible || bo.WorldAlpha <= 0 || !visibilityMatches(bo.VisibilityLayers, cullMask) {
		return
	}
	mode := bo.effectiveClipChildren()
	if mode != ClipChildrenOnly && mode != ClipChildrenAndDraw {
		drawBuiltItems(d, bo.clipSelfItems, sceneScope, cullMask, lightFilter, outerTintRGB, outerAlpha, outerTinted)
		bo.drawSubtreeDrawables(d, bo.clipChildDrawables, bo.clipChildItems, true, sceneScope, cullMask, lightFilter, outerTintRGB, outerAlpha, outerTinted)
		return
	}

	if restore := suppressCulledSprites([]*BuiltObject{bo}, cullMask, lightFilter); restore != nil {
		defer restore()
	}

	// Step 1: In "andDraw" mode, draw the parent itself behind its clipped children.
	if mode == ClipChildrenAndDraw && len(bo.clipSelfItems) > 0 {
		drawBuiltItems(d, bo.clipSelfItems, sceneScope, cullMask, lightFilter, outerTintRGB, outerAlpha, outerTinted)
	}

	// Step 2: Clip child subtree to the parent's non-transparent alpha via OffscreenCanvas + CompositeDestinationIn.
	if len(bo.clipChildItems) == 0 || len(bo.clipSelfItems) == 0 {
		return
	}

	depth := bo.clipDepth
	if depth >= maxCompositingNestDepth {
		bo.drawSubtreeDrawables(d, bo.clipChildDrawables, bo.clipChildItems, true, sceneScope, cullMask, lightFilter, outerTintRGB, outerAlpha, outerTinted)
		return
	}
	bo.clipDepth = depth + 1
	defer func() { bo.clipDepth = depth }()

	maskProbe := core.NewDrawing(nil)
	restoreMaskApp := bo.pushMaskSilhouetteAppearance()
	drawBuiltItems(maskProbe, bo.clipSelfItems, sceneScope, cullMask, lightFilter, 0, 1, false)
	restoreMaskApp()

	parentRect, hasRect := builtDrawingOpBounds(maskProbe)
	if !hasRect {
		return
	}
	scale := builtDrawingTransformScale(d)
	x0, y0, w, h, effScale, ok := sanitizeBuiltCompositingRect(parentRect, 0, scale)
	if !ok {
		return
	}

	targetSlot := builtNextTargetSlot(d, &bo.clipLastTarget, &bo.clipLastTargetOps, &bo.clipTargetUses)
	slotIdx := targetSlot*maxCompositingNestDepth + depth
	maskID := bo.ensureClipMaskSlot(slotIdx)
	childID := bo.ensureClipChildSlot(slotIdx)
	ver := nextBuiltCanvasGroupOffVer.Add(1)
	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}

	maskDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		maskDraw.Translate(-x0, -y0)
	}
	if builtCanReplayDrawing(maskProbe) {
		builtReplayDrawing(maskDraw, maskProbe)
	} else {
		restore := bo.pushMaskSilhouetteAppearance()
		drawBuiltItems(maskDraw, bo.clipSelfItems, sceneScope, cullMask, lightFilter, 0, 1, false)
		restore()
	}
	maskOff := &core.OffscreenCanvas{
		ID:      maskID,
		Version: ver,
		Size:    capSize,
		Scale:   effScale,
		Drawing: maskDraw,
	}
	maskSrc := core.ImageSource{Offscreen: maskOff, Size: capSize, Version: ver}

	childDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		childDraw.Translate(-x0, -y0)
	}
	bo.drawSubtreeDrawables(childDraw, bo.clipChildDrawables, bo.clipChildItems, true, sceneScope, cullMask, lightFilter, outerTintRGB, outerAlpha, outerTinted)
	childDraw.Save()
	childDraw.SetComposite(core.CompositeDestinationIn)
	childDraw.DrawImageIn(maskSrc, x0, y0, w, h)
	childDraw.Restore()

	childOff := &core.OffscreenCanvas{
		ID:      childID,
		Version: ver,
		Size:    capSize,
		Scale:   effScale,
		Drawing: childDraw,
	}
	childSrc := core.ImageSource{Offscreen: childOff, Size: capSize, Version: ver}
	d.DrawImageIn(childSrc, x0, y0, w, h)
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

func (bo *BuiltObject) insertCanvasGroupDrawable(dr layerDrawable) {
	if bo == nil {
		return
	}
	if owner := dr.owner(); owner != nil && owner != bo {
		owner.cgOwner = bo
	}
	n := len(bo.cgDrawables)
	if n == 0 || dr.z >= bo.cgDrawables[n-1].z {
		bo.cgDrawables = append(bo.cgDrawables, dr)
	} else {
		idx := n
		for i := 0; i < n; i++ {
			if bo.cgDrawables[i].z > dr.z {
				idx = i
				break
			}
		}
		bo.cgDrawables = append(bo.cgDrawables, layerDrawable{})
		copy(bo.cgDrawables[idx+1:], bo.cgDrawables[idx:])
		bo.cgDrawables[idx] = dr
	}
	_, _, _, _, _, _, _, bo.cgDrawItems = groupLayerDrawables(bo.cgDrawables)
}

func (bo *BuiltObject) removeCanvasGroupDrawable(target *BuiltObject) {
	if bo == nil || target == nil || len(bo.cgDrawables) == 0 {
		return
	}
	kept := bo.cgDrawables[:0]
	for _, dr := range bo.cgDrawables {
		if dr.owner() == target {
			continue
		}
		kept = append(kept, dr)
	}
	if len(kept) < len(bo.cgDrawables) {
		clear(bo.cgDrawables[len(kept):])
		bo.cgDrawables = kept
		_, _, _, _, _, _, _, bo.cgDrawItems = groupLayerDrawables(bo.cgDrawables)
	}
}

func (l *BuiltLayer) rebuildCanvasGroupDrawItems() {
	if l == nil {
		return
	}
	var walk func(objs []*BuiltObject)
	walk = func(objs []*BuiltObject) {
		for _, bo := range objs {
			if bo == nil {
				continue
			}
			if bo.clipActiveBuilt {
				_, _, _, _, _, _, _, bo.clipSelfItems = groupLayerDrawables(bo.clipSelfDrawables)
				_, _, _, _, _, _, _, bo.clipChildItems = groupLayerDrawables(bo.clipChildDrawables)
			}
			if bo.hasCanvasGroup() {
				_, _, _, _, _, _, _, bo.cgDrawItems = groupLayerDrawables(bo.cgDrawables)
				bo.InvalidateCache()
			}
			walk(bo.Children)
		}
	}
	walk(l.Objects)
}

func (l *BuiltLayer) appendSubtreeSkeletons(root *BuiltObject) {
	if l == nil || root == nil {
		return
	}
	var walk func(bo *BuiltObject)
	walk = func(bo *BuiltObject) {
		if bo == nil {
			return
		}
		if bo.Skeleton != nil && bo.Active() && !slices.Contains(l.Skeletons, bo) {
			l.Skeletons = append(l.Skeletons, bo)
		}
		for _, c := range bo.Children {
			walk(c)
		}
	}
	walk(root)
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
	if bo.cgAlpha <= 0 || bo.cgModulate&0xff == 0 {
		return
	}
	var outerMod core.Color
	if outerTinted {
		outerMod = outerTintRGB
	}
	tintRGB, alpha, tinted, hidden := combineSceneLayerModulate(outerMod, bo.cgModulate, bo.cgAlpha*outerAlpha)
	if hidden {
		return
	}

	// Suppress sprites inside this CanvasGroup that do not match cullMask or lightFilter
	// (needed when called directly from hasZ mode or isolated rendering).
	if restore := suppressCulledSprites([]*BuiltObject{bo}, cullMask, lightFilter); restore != nil {
		defer restore()
	}

	depth := bo.cgDepth
	if depth >= maxCompositingNestDepth {
		bo.drawSubtreeDrawables(d, bo.cgDrawables, bo.cgDrawItems, false, sceneScope, cullMask, lightFilter, 0, 1, false)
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
	dpr := float32(1)
	budgetScale := cg.EffectiveScale()
	if cg.CacheAsTexture && scope != nil && reqScale <= 0 {
		dpr = builtScopePixelRatio(scope)
		budgetScale = dpr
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
			bo.drawSubtreeDrawables(probe, bo.cgDrawables, bo.cgDrawItems, false, sceneScope, cullMask, lightFilter, 0, 1, false)
			rawRect, hasRect = builtDrawingOpBounds(probe)
		}
		if !hasRect {
			return
		}
		var ok bool
		x0, y0, w, h, effScale, ok = sanitizeBuiltCompositingRect(rawRect, cg.Padding, budgetScale)
		if !ok {
			return
		}
	}

	liveRecord := func(offDraw *core.Drawing) {
		if restore := suppressCulledSprites([]*BuiltObject{bo}, cullMask, lightFilter); restore != nil {
			defer restore()
		}
		bo.drawSubtreeDrawables(offDraw, bo.cgDrawables, bo.cgDrawItems, false, sceneScope, cullMask, lightFilter, 0, 1, false)
	}
	recordSubtree := func(offDraw *core.Drawing) {
		if probe != nil && builtCanReplayDrawing(probe) {
			builtReplayDrawing(offDraw, probe)
			return
		}
		bo.drawSubtreeDrawables(offDraw, bo.cgDrawables, bo.cgDrawItems, false, sceneScope, cullMask, lightFilter, 0, 1, false)
	}

	var src core.ImageSource
	if cg.CacheAsTexture {
		if bo.cgCache == nil {
			bo.cgCache = &retainedTextureCache{dirty: true}
		}
		src = bo.cgCache.acquire(scope, x0, y0, w, h, reqScale, effScale, dpr, cullMask, lightFilter, recordSubtree, liveRecord)
	} else {
		targetSlot := builtNextTargetSlot(d, &bo.cgLastTarget, &bo.cgLastTargetOps, &bo.cgTargetUses)
		slotID := bo.ensureCanvasGroupSlot(targetSlot*maxCompositingNestDepth + depth)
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

type builtBoundsDrawState struct {
	xform     math2d.Affine
	lineWidth float32
}

// builtDrawingOpBounds estimates the bounding box of recorded 2D ops in d
// (rects, round rects, images, atlas sprites, meshes, shaders, arcs, ellipses,
// and filled/stroked paths).
func builtDrawingOpBounds(d *core.Drawing) (math2d.Rect, bool) {
	if d == nil || len(d.Ops) == 0 {
		return math2d.Rect{}, false
	}
	cur := builtBoundsDrawState{xform: math2d.Identity(), lineWidth: 1}
	var stack []builtBoundsDrawState
	var union math2d.Rect
	has := false
	addTransformed := func(tr math2d.Rect) {
		if tr.W <= 0 || tr.H <= 0 || !isFinite(tr.X) || !isFinite(tr.Y) || !isFinite(tr.W) || !isFinite(tr.H) {
			return
		}
		if !has {
			union = tr
			has = true
		} else {
			union = union.Union(tr)
		}
	}
	add := func(r math2d.Rect) {
		if r.W <= 0 || r.H <= 0 || !isFinite(r.X) || !isFinite(r.Y) || !isFinite(r.W) || !isFinite(r.H) {
			return
		}
		addTransformed(cur.xform.TransformRect(r))
	}

	var pathMinX, pathMinY, pathMaxX, pathMaxY float32
	hasPath := false
	addPathPoint := func(px, py float32) {
		if !isFinite(px) || !isFinite(py) {
			return
		}
		tp := cur.xform.TransformPoint(math2d.Vec2{X: px, Y: py})
		if !isFinite(tp.X) || !isFinite(tp.Y) {
			return
		}
		if !hasPath {
			pathMinX, pathMaxX = tp.X, tp.X
			pathMinY, pathMaxY = tp.Y, tp.Y
			hasPath = true
		} else {
			pathMinX = min(pathMinX, tp.X)
			pathMaxX = max(pathMaxX, tp.X)
			pathMinY = min(pathMinY, tp.Y)
			pathMaxY = max(pathMaxY, tp.Y)
		}
	}
	strokePad := func() float32 {
		lw := cur.lineWidth
		if !isFinite(lw) || lw <= 0 {
			lw = 1
		}
		sx := float32(math.Hypot(float64(cur.xform.A), float64(cur.xform.B)))
		sy := float32(math.Hypot(float64(cur.xform.C), float64(cur.xform.D)))
		sc := max(sx, sy)
		if !isFinite(sc) || sc <= 0 {
			sc = 1
		}
		return max(lw*0.5*sc, 0.5)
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
			cur.xform = cur.xform.Mul(math2d.Translate(op.X, op.Y))
		case core.DrawScale:
			cur.xform = cur.xform.Mul(math2d.Scale(op.X, op.Y))
		case core.DrawRotate:
			cur.xform = cur.xform.Mul(math2d.Rotate(op.A))
		case core.DrawTransform:
			cur.xform = cur.xform.Mul(math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y})
		case core.DrawSetTransform:
			cur.xform = math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y}
		case core.DrawLineWidth:
			if isFinite(op.W) && op.W > 0 {
				cur.lineWidth = op.W
			}
		case core.DrawBeginPath:
			hasPath = false
		case core.DrawMoveTo, core.DrawLineTo:
			addPathPoint(op.X, op.Y)
		case core.DrawQuadTo:
			addPathPoint(op.X1, op.Y1)
			addPathPoint(op.X, op.Y)
		case core.DrawCubicTo:
			addPathPoint(op.X1, op.Y1)
			addPathPoint(op.X2, op.Y2)
			addPathPoint(op.X, op.Y)
		case core.DrawFill:
			if hasPath {
				w := pathMaxX - pathMinX
				h := pathMaxY - pathMinY
				if w > 0 && h > 0 {
					addTransformed(math2d.Rect{X: pathMinX, Y: pathMinY, W: w, H: h})
				}
			}
		case core.DrawStroke:
			if hasPath {
				pad := strokePad()
				addTransformed(math2d.Rect{
					X: pathMinX - pad,
					Y: pathMinY - pad,
					W: (pathMaxX - pathMinX) + 2*pad,
					H: (pathMaxY - pathMinY) + 2*pad,
				})
			}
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
		case core.DrawArc:
			r := float32(math.Abs(float64(op.R)))
			if r > 0 {
				add(math2d.Rect{X: op.X - r, Y: op.Y - r, W: 2 * r, H: 2 * r})
			}
		case core.DrawEllipse:
			rx := float32(math.Abs(float64(op.R)))
			ry := float32(math.Abs(float64(op.RY)))
			if rx > 0 && ry > 0 {
				add(math2d.Rect{X: op.X - rx, Y: op.Y - ry, W: 2 * rx, H: 2 * ry})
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

func (l *BuiltLayer) ensureIsolateSlot(idx int) uint64 {
	for len(l.isolateSlots) <= idx {
		l.isolateSlots = append(l.isolateSlots, allocBuiltOffscreenID(builtSceneCanvasGroupOffscreenBase, &nextBuiltCanvasGroupOffID))
	}
	return l.isolateSlots[idx]
}

func (l *BuiltLayer) buildIsolatedSource(
	d *core.Drawing,
	view *tilemap.Camera,
	sceneScope *core.Scope,
	cullMask uint32,
	lightFilter objectLightFilter,
) (src core.ImageSource, x0, y0, w, h float32, ok bool) {
	probe := core.NewDrawing(nil)
	l.drawUnmodulatedContent(probe, view, sceneScope, cullMask, lightFilter)
	rawRect, rok := builtDrawingOpBounds(probe)
	if !rok {
		return core.ImageSource{}, 0, 0, 0, 0, false
	}
	var effScale float32
	x0, y0, w, h, effScale, ok = sanitizeBuiltCompositingRect(rawRect, 0, 1)
	if !ok {
		return core.ImageSource{}, 0, 0, 0, 0, false
	}
	isoSlot := builtNextTargetSlot(d, &l.isolateLastTarget, &l.isolateLastOps, &l.isolateTargetUses)
	isoID := l.ensureIsolateSlot(isoSlot)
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
		ID:      isoID,
		Version: ver,
		Size:    capSize,
		Scale:   effScale,
		Drawing: offDraw,
	}
	return core.ImageSource{Offscreen: off, Size: capSize, Version: ver}, x0, y0, w, h, true
}

func (l *BuiltLayer) drawRepeatedIsolated(
	d *core.Drawing,
	minCol, maxCol, minRow, maxRow int,
	rx, ry bool,
	sceneScope *core.Scope,
	sceneMod core.Color,
	cullMask uint32,
	lightFilter objectLightFilter,
) {
	tintRGB, alpha, tinted, hidden := combineSceneLayerModulate(sceneMod, l.Tint, l.effectiveOpacity())
	if hidden {
		return
	}
	src, x0, y0, w, h, ok := l.buildIsolatedSource(d, nil, sceneScope, cullMask, lightFilter)
	if !ok {
		return
	}
	for row := minRow; row <= maxRow; row++ {
		var ty float32
		if ry {
			ty = float32(row) * l.RepeatHeight
		}
		for col := minCol; col <= maxCol; col++ {
			var tx float32
			if rx {
				tx = float32(col) * l.RepeatWidth
			}
			compositeBuiltOffscreen(d, src, x0+tx, y0+ty, w, h, tintRGB, alpha, tinted, core.CompositeSourceOver, nil, nil)
		}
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
		dpr := float32(1)
		if scope != nil {
			dpr = builtScopePixelRatio(scope)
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
			x0, y0, w, h, effScale, ok = sanitizeBuiltCompositingRect(rawRect, 0, dpr)
			if !ok {
				return true
			}
		}
		liveRecord := func(offDraw *core.Drawing) {
			l.drawUnmodulatedContent(offDraw, nil, sceneScope, cullMask, lightFilter)
		}
		src := l.texCache.acquire(scope, x0, y0, w, h, 0, effScale, dpr, cullMask, lightFilter, func(offDraw *core.Drawing) {
			if probe != nil && builtCanReplayDrawing(probe) {
				builtReplayDrawing(offDraw, probe)
				return
			}
			l.drawUnmodulatedContent(offDraw, nil, sceneScope, cullMask, lightFilter)
		}, liveRecord)
		compositeBuiltOffscreen(d, src, x0, y0, w, h, tintRGB, alpha, tinted, core.CompositeSourceOver, nil, nil)
		return true
	}

	// Isolate (per-frame offscreen compositing without retained caching).
	src, x0, y0, w, h, ok := l.buildIsolatedSource(d, view, sceneScope, cullMask, lightFilter)
	if !ok {
		return true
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

func (l *BuiltLayer) canDraw(sceneMod core.Color) bool {
	if l == nil || !l.Visible {
		return false
	}
	scale := l.effectiveScale()
	if !isFinite(scale) || scale == 0 || !isFinite(l.Rotation) {
		return false
	}
	_, _, _, hidden := combineSceneLayerModulate(sceneMod, l.Tint, l.effectiveOpacity())
	return !hidden
}

func (l *BuiltLayer) countActiveBackBufferCopies(sceneMod core.Color, cullMask uint32) int {
	if !l.canDraw(sceneMod) || !visibilityMatches(l.VisibilityLayers, cullMask) {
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
		} else if shifted, ok := builtShiftDrawing(curBuf, -x0, -y0); ok {
			capDraw = shifted
		} else if builtCanReplayDrawing(curBuf) {
			capDraw = core.NewDrawing(nil)
			capDraw.Translate(-x0, -y0)
			builtReplayDrawing(capDraw, curBuf)
		} else {
			capDraw = core.NewDrawing(nil)
			capDraw.Translate(-x0, -y0)
			passID := bo.ensureBackBufferPassID(useIdx)
			if _, _, passW, passH, pScale, pok := sanitizeBuiltCompositingRect(math2d.Rect{W: max(w, x0+w), H: max(h, y0+h)}, 0, effScale); pok {
				passSize := core.Size{Width: core.Points(passW), Height: core.Points(passH)}
				passOff := &core.OffscreenCanvas{ID: passID, Version: ver, Size: passSize, Scale: pScale, Drawing: curBuf}
				capDraw.DrawImageIn(core.ImageSource{Offscreen: passOff, Size: passSize, Version: ver}, 0, 0, passW, passH)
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
		finalTarget.Save()
		builtReplayDrawing(finalTarget, curBuf)
		finalTarget.Restore()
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
		if !hasMore {
			builtReplayOrBlitFallback(finalTarget, curBuf, vw, vh, bo.ensureBackBufferPassID(useIdx))
			return finalTarget
		}
		return curBuf
	}
	passID := bo.ensureBackBufferPassID(useIdx)
	var passOff *core.OffscreenCanvas
	var drawPX, drawPY, drawPW, drawPH float32
	if shifted, ok := builtShiftDrawing(curBuf, -px0, -py0); ok {
		passSize := core.Size{Width: core.Points(pw), Height: core.Points(ph)}
		passOff = &core.OffscreenCanvas{ID: passID, Version: ver, Size: passSize, Scale: pScale, Drawing: shifted}
		drawPX, drawPY, drawPW, drawPH = px0, py0, pw, ph
	} else {
		_, _, natW, natH, natScale, nok := sanitizeBuiltCompositingRect(math2d.Rect{W: max(pw, px0+pw), H: max(ph, py0+ph)}, 0, pScale)
		if !nok {
			bo.backBufferImage = core.ImageSource{}
			bo.backBufferBounds = core.Bounds{}
			if !hasMore {
				builtReplayOrBlitFallback(finalTarget, curBuf, vw, vh, passID)
				return finalTarget
			}
			return curBuf
		}
		passSize := core.Size{Width: core.Points(natW), Height: core.Points(natH)}
		passOff = &core.OffscreenCanvas{ID: passID, Version: ver, Size: passSize, Scale: natScale, Drawing: curBuf}
		drawPX, drawPY, drawPW, drawPH = 0, 0, natW, natH
	}
	passSrc := core.ImageSource{Offscreen: passOff, Size: passOff.Size, Version: ver}
	rectDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		rectDraw.Translate(-x0, -y0)
	}
	rectDraw.DrawImageIn(passSrc, drawPX, drawPY, drawPW, drawPH)
	rectOff := &core.OffscreenCanvas{ID: capID, Version: ver, Size: capSize, Scale: effScale, Drawing: rectDraw}
	src := core.ImageSource{Offscreen: rectOff, Size: capSize, Version: ver}
	bo.backBufferImage = src
	bo.backBufferBounds = capBounds
	if bo.OnBackBufferCapture != nil {
		bo.OnBackBufferCapture(src, capBounds)
	}
	if hasMore {
		nextBuf := core.NewDrawing(nil)
		nextBuf.DrawImageIn(passSrc, drawPX, drawPY, drawPW, drawPH)
		return nextBuf
	}
	finalTarget.Save()
	finalTarget.SetComposite(core.CompositeSourceOver)
	finalTarget.DrawImageIn(passSrc, drawPX, drawPY, drawPW, drawPH)
	finalTarget.Restore()
	return finalTarget
}

func builtReplayOrBlitFallback(dst, src *core.Drawing, vw, vh float32, passID uint64) {
	if dst == nil || src == nil || len(src.Ops) == 0 {
		return
	}
	if builtCanReplayDrawing(src) {
		dst.Save()
		builtReplayDrawing(dst, src)
		dst.Restore()
		return
	}
	var rawRect math2d.Rect
	hasRect := false
	if isFinite(vw) && isFinite(vh) && vw > 0 && vh > 0 {
		rawRect = math2d.Rect{W: vw, H: vh}
		hasRect = true
	} else if dr, ok := builtDrawingOpBounds(src); ok {
		rawRect = dr
		hasRect = true
	}
	if !hasRect {
		return
	}
	x0, y0, w, h, effScale, ok := sanitizeBuiltCompositingRect(rawRect, 0, 1)
	if !ok {
		return
	}
	ver := nextBuiltBackBufferOffVer.Add(1)
	if shifted, ok := builtShiftDrawing(src, -x0, -y0); ok {
		sz := core.Size{Width: core.Points(w), Height: core.Points(h)}
		off := &core.OffscreenCanvas{ID: passID, Version: ver, Size: sz, Scale: effScale, Drawing: shifted}
		dst.Save()
		dst.SetComposite(core.CompositeSourceOver)
		dst.DrawImageIn(core.ImageSource{Offscreen: off, Size: sz, Version: ver}, x0, y0, w, h)
		dst.Restore()
		return
	}
	_, _, natW, natH, natScale, nok := sanitizeBuiltCompositingRect(math2d.Rect{W: max(w, x0+w), H: max(h, y0+h)}, 0, effScale)
	if !nok {
		return
	}
	sz := core.Size{Width: core.Points(natW), Height: core.Points(natH)}
	off := &core.OffscreenCanvas{ID: passID, Version: ver, Size: sz, Scale: natScale, Drawing: src}
	dst.Save()
	dst.SetComposite(core.CompositeSourceOver)
	dst.DrawImageIn(core.ImageSource{Offscreen: off, Size: sz, Version: ver}, 0, 0, natW, natH)
	dst.Restore()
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
		if layer.countActiveBackBufferCopies(s.Modulate, s.CullMask) == 0 {
			drawOneLayer(curBuf, layer, lightFilterAll)
			continue
		}
		curBuf = s.drawBuiltLayerSegmentedBackBuffer(curBuf, d, vw, vh, layer, lightFilterAll, &remaining, bbcUses, nil)
	}
	if curBuf != d {
		flushID := allocBuiltOffscreenID(builtSceneBackBufferOffscreenBase, &nextBuiltBackBufferOffID)
		builtReplayOrBlitFallback(d, curBuf, vw, vh, flushID)
	}
}

func (s *BuiltScene) drawLitWithBackBufferCopies(
	d *core.Drawing,
	visible []*BuiltLayer,
	vw, vh float32,
	totalCopies int,
	hasMasks, hasLayerRange, hasZRange bool,
	drawOneLayer func(dst *core.Drawing, layer *BuiltLayer, filter objectLightFilter),
	drawOneLayerZ func(dst *core.Drawing, layer *BuiltLayer, filter objectLightFilter, hasZ bool, targetZ int),
) {
	curBuf := core.NewDrawing(nil)
	if s.HasBackground && vw > 0 && vh > 0 {
		curBuf.Save().SetFillColor(s.BackgroundColor).FillRect(0, 0, vw, vh).Restore()
	}
	remaining := totalCopies
	bbcUses := make(map[*BuiltObject]int, totalCopies)
	canIsolate := vw > 0 && vh > 0
	drewBelow := false
	runIdx := 0

	drawLightsFor := func(dst *core.Drawing, mask uint32, rf lights2d.RangeFilter) {
		if !hasLayerRange && !hasZRange {
			if hasMasks {
				s.drawLights2DMask(dst, vw, vh, mask)
			} else {
				s.drawLights2D(dst, vw, vh)
			}
			return
		}
		effMask := ^uint32(0)
		if hasMasks {
			effMask = mask
		}
		s.drawLights2DMaskRange(dst, vw, vh, effMask, rf)
	}

	hasWorld := false
	unlitObjs := make([]bool, len(visible))
	for i, l := range visible {
		if l.Space == SpaceWorld {
			hasWorld = true
			unlitObjs[i] = l.LightMask != 0 && l.hasUnlitObjects()
		}
	}
	if !hasWorld {
		drawLightsFor(curBuf, ^uint32(0), lights2d.RangeFilter{})
	}

	for i := 0; i < len(visible); {
		l := visible[i]
		lBBC := l.countActiveBackBufferCopies(s.Modulate, s.CullMask)
		if l.Space != SpaceWorld || l.LightMask == 0 {
			if lBBC > 0 {
				curBuf = s.drawBuiltLayerSegmentedBackBuffer(curBuf, d, vw, vh, l, lightFilterAll, &remaining, bbcUses, nil)
			} else {
				drawOneLayer(curBuf, l, lightFilterAll)
			}
			drewBelow = true
			i++
			continue
		}
		mask := l.LightMask
		if lBBC > 0 {
			rf := lights2d.RangeFilter{HasLayer: hasLayerRange, Layer: l.Order}
			part := lightFilterAll
			if unlitObjs[i] {
				part = lightFilterLitOnly
			}
			lightSeg := func(dst *core.Drawing, drawSeg func(*core.Drawing)) {
				if drewBelow && canIsolate {
					s.drawIsolatedLitRun(dst, vw, vh, runIdx, drawSeg, func(ld *core.Drawing) { drawLightsFor(ld, mask, rf) })
				} else {
					drawSeg(dst)
					drawLightsFor(dst, mask, rf)
				}
				drewBelow = true
				runIdx++
			}
			curBuf = s.drawBuiltLayerSegmentedBackBuffer(curBuf, d, vw, vh, l, part, &remaining, bbcUses, lightSeg)
			if unlitObjs[i] {
				drawOneLayer(curBuf, l, lightFilterUnlitOnly)
			}
			drewBelow = true
			i++
			continue
		}
		if hasZRange {
			zs := l.distinctZs()
			if len(zs) == 0 {
				rf := lights2d.RangeFilter{HasLayer: hasLayerRange, Layer: l.Order, HasZ: true, Z: 0}
				drawGroup := func(dst *core.Drawing) {
					drawOneLayerZ(dst, l, lightFilterAll, true, 0)
				}
				if drewBelow && canIsolate {
					s.drawIsolatedLitRun(curBuf, vw, vh, runIdx, drawGroup, func(ld *core.Drawing) { drawLightsFor(ld, mask, rf) })
				} else {
					drawGroup(curBuf)
					drawLightsFor(curBuf, mask, rf)
				}
				drewBelow = true
				runIdx++
				i++
				continue
			}
			for _, z := range zs {
				hasLit, hasUnlit := l.hasLitOrUnlitAtZ(z)
				if hasLit {
					part := lightFilterAll
					if hasUnlit {
						part = lightFilterLitOnly
					}
					rf := lights2d.RangeFilter{HasLayer: hasLayerRange, Layer: l.Order, HasZ: true, Z: z}
					drawSlice := func(dst *core.Drawing) {
						drawOneLayerZ(dst, l, part, true, z)
					}
					if drewBelow && canIsolate {
						s.drawIsolatedLitRun(curBuf, vw, vh, runIdx, drawSlice, func(ld *core.Drawing) { drawLightsFor(ld, mask, rf) })
					} else {
						drawSlice(curBuf)
						drawLightsFor(curBuf, mask, rf)
					}
					drewBelow = true
					runIdx++
				}
				if hasUnlit {
					drawOneLayerZ(curBuf, l, lightFilterUnlitOnly, true, z)
					drewBelow = true
				}
			}
			i++
			continue
		}

		order := l.Order
		end := i + 1
		for end < len(visible) && !unlitObjs[end-1] && visible[end].Space == SpaceWorld &&
			visible[end].LightMask == mask && (!hasLayerRange || visible[end].Order == order) &&
			visible[end].countActiveBackBufferCopies(s.Modulate, s.CullMask) == 0 {
			end++
		}
		group, groupUnlit := visible[i:end], unlitObjs[i:end]
		rf := lights2d.RangeFilter{HasLayer: hasLayerRange, Layer: order}
		drawGroup := func(dst *core.Drawing) {
			for j, gl := range group {
				part := lightFilterAll
				if groupUnlit[j] {
					part = lightFilterLitOnly
				}
				drawOneLayer(dst, gl, part)
			}
		}
		if drewBelow && canIsolate {
			s.drawIsolatedLitRun(curBuf, vw, vh, runIdx, drawGroup, func(ld *core.Drawing) { drawLightsFor(ld, mask, rf) })
		} else {
			drawGroup(curBuf)
			drawLightsFor(curBuf, mask, rf)
		}
		if groupUnlit[len(group)-1] {
			drawOneLayer(curBuf, group[len(group)-1], lightFilterUnlitOnly)
		}
		drewBelow = true
		runIdx++
		i = end
	}
	if curBuf != d {
		flushID := allocBuiltOffscreenID(builtSceneBackBufferOffscreenBase, &nextBuiltBackBufferOffID)
		builtReplayOrBlitFallback(d, curBuf, vw, vh, flushID)
	}
}

func (s *BuiltScene) drawBuiltLayerSegmentedBackBuffer(
	curBuf *core.Drawing,
	finalTarget *core.Drawing,
	vw, vh float32,
	layer *BuiltLayer,
	lightFilter objectLightFilter,
	remaining *int,
	bbcUses map[*BuiltObject]int,
	lightSegment func(dst *core.Drawing, drawSeg func(*core.Drawing)),
) *core.Drawing {
	scale := layer.effectiveScale()
	if !isFinite(scale) || scale == 0 || !isFinite(layer.Rotation) {
		return curBuf
	}
	tintRGB, alpha, tinted, hidden := combineSceneLayerModulate(s.Modulate, layer.Tint, layer.effectiveOpacity())
	if hidden {
		return curBuf
	}
	if restore := suppressCulledSprites(layer.Objects, s.CullMask, lightFilter); restore != nil {
		defer restore()
	}
	modActive := tinted || alpha < 1
	var layerView *tilemap.Camera
	var minCol, maxCol, minRow, maxRow int
	var rx, ry bool
	var lc builtLayerCamera
	useCam := layer.usesCamera(s.Camera)
	if useCam {
		lc = s.layerCameraParams(layer, vw, vh)
		contentX, contentY := lc.pcamX, lc.pcamY
		contentZoom := lc.zoom
		contentRot := lc.rot
		if layer.Rotation != 0 || scale != 1 {
			rxp, ryp := float64(lc.pcamX), float64(lc.pcamY)
			if layer.Rotation != 0 {
				sn, cs := math.Sincos(float64(-layer.Rotation))
				rxp, ryp = rxp*cs-ryp*sn, rxp*sn+ryp*cs
			}
			contentX = float32(rxp / float64(scale))
			contentY = float32(ryp / float64(scale))
			contentZoom = lc.zoom * float32(math.Abs(float64(scale)))
			contentRot = lc.rot - layer.Rotation
		}
		if !s.DrawAllTiles && vw > 0 && vh > 0 {
			layerView = &tilemap.Camera{
				X:        contentX,
				Y:        contentY,
				Zoom:     contentZoom,
				Rotation: contentRot,
				Width:    vw,
				Height:   vh,
			}
		}
		minCol, maxCol, minRow, maxRow, rx, ry = layer.RepeatTileRanges(contentX, contentY, vw, vh, contentZoom, contentRot)
	} else {
		layerView = s.screenTileView(vw, vh)
	}

	applyLayerXform := func(dst *core.Drawing, drawContent func(*core.Drawing, *tilemap.Camera)) {
		if useCam {
			cx, cy := vw/2, vh/2
			pcamX, pcamY := lc.pcamX, lc.pcamY
			zoom, rot := lc.zoom, lc.rot
			dst.Save()
			if zoom == 1 && rot == 0 {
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
				if rot != 0 {
					dst.Rotate(-rot)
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
			if !rx && !ry {
				drawContent(dst, layerView)
			} else {
				for row := minRow; row <= maxRow; row++ {
					var ty float32
					if ry {
						ty = float32(row) * layer.RepeatHeight
					}
					for col := minCol; col <= maxCol; col++ {
						var tx float32
						if rx {
							tx = float32(col) * layer.RepeatWidth
						}
						tv := layerView
						if tv != nil && (tx != 0 || ty != 0) {
							copyView := *tv
							copyView.X -= tx
							copyView.Y -= ty
							tv = &copyView
						}
						if tx != 0 || ty != 0 {
							dst.Save()
							dst.Translate(tx, ty)
						}
						drawContent(dst, tv)
						if tx != 0 || ty != 0 {
							dst.Restore()
						}
					}
				}
			}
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
		drawContent(dst, layerView)
		if hasXform {
			dst.Restore()
		}
	}

	emitSegment := func(dst *core.Drawing, drawFn func(*core.Drawing)) {
		if lightSegment != nil {
			lightSegment(dst, drawFn)
			return
		}
		drawFn(dst)
	}

	drawTilemaps := lightFilter != lightFilterUnlitOnly
	if layer.needsYSort() {
		return layer.drawYSortedWithBackBufferCopies(
			curBuf, finalTarget, vw, vh, s.CacheScope, s.CullMask, lightFilter,
			tintRGB, alpha, tinted, modActive, drawTilemaps, layerView,
			applyLayerXform, emitSegment, bbcUses, remaining,
		)
	}
	if drawTilemaps && layer.Map != nil && layer.Map.HasAltZ() {
		// Interleave tilemap Z slices with object drawables around BackBufferCopy points.
		if layer.Tilemap != nil {
			emitSegment(curBuf, func(dst *core.Drawing) {
				applyLayerXform(dst, func(sub *core.Drawing, _ *tilemap.Camera) {
					if !modActive {
						layer.Tilemap.Draw(sub)
					} else {
						drawBatchWithModulate(layer.Tilemap, sub, tintRGB, alpha, tinted)
					}
				})
			})
		}
		mapZs := layer.Map.DistinctZs()
		mapZi := 0
		drawOneDrawable := func(dst *core.Drawing, dr layerDrawable) {
			switch {
			case dr.sprite != nil:
				if dr.sprite.Sprite == nil || dr.sprite.Atlas == nil || !objectMatchesLightFilter(dr.sprite, lightFilter) {
					return
				}
				b := sprite.Batch{Atlas: dr.sprite.Atlas, Sprites: []*sprite.Sprite{dr.sprite.Sprite}}
				if !modActive {
					b.Draw(dst)
				} else {
					drawBatchWithModulate(&b, dst, tintRGB, alpha, tinted)
				}
			case dr.emitter != nil:
				drawEmitterWithModulate(dr.emitter, dst, s.CullMask, lightFilter, tintRGB, alpha, modActive)
			case dr.effect != nil:
				if dr.effect.Effect != nil && dr.effect.WorldVisible && visibilityMatches(dr.effect.VisibilityLayers, s.CullMask) && objectMatchesLightFilter(dr.effect, lightFilter) {
					dr.effect.Effect.DrawSlot(dr.effectSlot, dst)
				}
			case dr.skel != nil:
				drawSkeletonWithModulate(dr.skel, dst, s.CullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			case dr.poly != nil:
				if dr.poly.Polygon != nil && dr.poly.WorldVisible && visibilityMatches(dr.poly.VisibilityLayers, s.CullMask) && objectMatchesLightFilter(dr.poly, lightFilter) {
					drawMesh2DObject(dst, dr.poly, &dr.poly.Polygon.Tint, dr.poly.Polygon.Draw, tintRGB, alpha, tinted)
				}
			case dr.line != nil:
				if dr.line.Line != nil && dr.line.WorldVisible && visibilityMatches(dr.line.VisibilityLayers, s.CullMask) && objectMatchesLightFilter(dr.line, lightFilter) {
					drawMesh2DObject(dst, dr.line, &dr.line.Line.Tint, dr.line.Line.Draw, tintRGB, alpha, tinted)
				}
			case dr.tiling != nil:
				drawTilingSpriteWithModulate(dr.tiling, dst, s.CullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			case dr.nineSlice != nil:
				drawNineSliceWithModulate(dr.nineSlice, dst, s.CullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			case dr.graphics != nil:
				drawGraphicsWithModulate(dr.graphics, dst, s.CullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			case dr.clipChildren != nil:
				dr.clipChildren.drawClipChildren(dst, s.CacheScope, s.CullMask, lightFilter, tintRGB, alpha, tinted)
			case dr.canvasGroup != nil:
				dr.canvasGroup.drawCanvasGroup(dst, s.CacheScope, s.CullMask, lightFilter, tintRGB, alpha, tinted)
			case dr.customDraw != nil:
				drawCustomObjectHook(dr.customDraw, dst, s.CullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			}
		}
		segStart := 0
		flushDrawableRange := func(endIdx int, upToZ int, hasZLimit bool) {
			hasMapSlices := false
			for k := mapZi; k < len(mapZs); k++ {
				if !hasZLimit || mapZs[k] <= upToZ {
					hasMapSlices = true
					break
				}
			}
			if segStart >= endIdx && !hasMapSlices {
				return
			}
			slice := layer.drawables[segStart:endIdx]
			startZi := mapZi
			for mapZi < len(mapZs) && (!hasZLimit || mapZs[mapZi] <= upToZ) {
				mapZi++
			}
			zSlice := mapZs[startZi:mapZi]
			emitSegment(curBuf, func(dst *core.Drawing) {
				applyLayerXform(dst, func(sub *core.Drawing, tv *tilemap.Camera) {
					di := 0
					for _, z := range zSlice {
						for di < len(slice) && slice[di].z < z {
							drawOneDrawable(sub, slice[di])
							di++
						}
						if !modActive {
							layer.Map.DrawZ(sub, tv, z)
						} else {
							drawTilemapZWithModulate(layer.Map, sub, tv, z, tintRGB, alpha, tinted)
						}
					}
					for di < len(slice) {
						drawOneDrawable(sub, slice[di])
						di++
					}
				})
			})
		}
		for i := range layer.drawables {
			bo := layer.drawables[i].backBuffer
			if bo == nil || !bo.backBufferActive() || !visibilityMatches(bo.VisibilityLayers, s.CullMask) {
				continue
			}
			flushDrawableRange(i, layer.drawables[i].z, true)
			*remaining--
			useIdx := bbcUses[bo]
			bbcUses[bo] = useIdx + 1
			curBuf = bo.finalizeBackBufferSegment(finalTarget, curBuf, vw, vh, useIdx, *remaining > 0)
			segStart = i + 1
		}
		flushDrawableRange(len(layer.drawables), 0, false)
		return curBuf
	}

	// Non-AltZ path: draw tilemap/map first (beneath all objects).
	if drawTilemaps && (layer.Tilemap != nil || layer.Map != nil) {
		emitSegment(curBuf, func(dst *core.Drawing) {
			applyLayerXform(dst, func(sub *core.Drawing, tv *tilemap.Camera) {
				if layer.Tilemap != nil {
					if !modActive {
						layer.Tilemap.Draw(sub)
					} else {
						drawBatchWithModulate(layer.Tilemap, sub, tintRGB, alpha, tinted)
					}
				}
				if layer.Map != nil {
					if !modActive {
						layer.Map.Draw(sub, tv)
					} else {
						drawTilemapWithModulate(layer.Map, sub, tv, tintRGB, alpha, tinted)
					}
				}
			})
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
			emitSegment(curBuf, func(dst *core.Drawing) {
				applyLayerXform(dst, func(sub *core.Drawing, _ *tilemap.Camera) {
					drawBuiltItems(sub, slice, s.CacheScope, s.CullMask, lightFilter, tintRGB, alpha, tinted)
				})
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
		emitSegment(curBuf, func(dst *core.Drawing) {
			applyLayerXform(dst, func(sub *core.Drawing, _ *tilemap.Camera) {
				drawBuiltItems(sub, slice, s.CacheScope, s.CullMask, lightFilter, tintRGB, alpha, tinted)
			})
		})
	}
	return curBuf
}
