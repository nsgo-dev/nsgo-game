package scene

import (
	"math"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// Top-4-bit offscreen ID prefixes reserved for pkg/scene compositing primitives,
	// strictly disjoint from core.OffscreenImage (0), pkg/sprite (1<<60),
	// pkg/postfx (1<<61), pkg/lights2d (1<<62), pkg/scene DrawLit ((1<<62)|(1<<60)),
	// pkg/sceneformat ((1<<62)|(1<<61)), and pkg/scene Transition ((1<<62)|(1<<61)|(1<<60)).
	sceneCanvasGroupOffscreenIDBase uint64 = 1 << 63
	sceneBackBufferOffscreenIDBase  uint64 = (1 << 63) | (1 << 60)

	sceneOffscreenLowMask   uint64 = (uint64(1) << 60) - 1
	maxCompositingDim              = 4096
	maxCompositingPixels           = 1 << 24
	maxCompositingPadding          = 256
	maxCompositingScale            = 4.0
	minCompositingScale            = 0.0625
	maxCompositingNestDepth        = 8
)

var (
	nextSceneCanvasGroupOffscreenID  atomic.Uint64
	nextSceneCanvasGroupOffscreenVer atomic.Uint64
	nextSceneBackBufferOffscreenID   atomic.Uint64
	nextSceneBackBufferOffscreenVer  atomic.Uint64
)

func allocSceneOffscreenID(prefix uint64, counter *atomic.Uint64) uint64 {
	n := counter.Add(1) & sceneOffscreenLowMask
	if n == 0 {
		n = counter.Add(1) & sceneOffscreenLowMask
	}
	return prefix | n
}

func sanitizeCompositingPadding(v float32) float32 {
	f := float64(v)
	if !(f > 0) || math.IsInf(f, 0) {
		return 0
	}
	if f > maxCompositingPadding {
		return maxCompositingPadding
	}
	return v
}

func sanitizeCompositingScale(scale float32) float32 {
	f := float64(scale)
	if !(f > 0) || math.IsInf(f, 0) {
		return 1
	}
	if f < minCompositingScale {
		return minCompositingScale
	}
	if f > maxCompositingScale {
		return maxCompositingScale
	}
	return scale
}

type boundsState uint8

const (
	boundsUnset boundsState = iota
	boundsValid
	boundsInvalid
)

func classifyBounds(b core.Bounds) (math2d.Rect, boundsState) {
	x, y := float32(b.Origin.X), float32(b.Origin.Y)
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if !isFinite32(x) || !isFinite32(y) || !isFinite32(w) || !isFinite32(h) {
		return math2d.Rect{}, boundsInvalid
	}
	if w < 0 || h < 0 {
		return math2d.Rect{}, boundsInvalid
	}
	if w == 0 || h == 0 {
		if x != 0 || y != 0 || w != 0 || h != 0 {
			return math2d.Rect{}, boundsInvalid
		}
		return math2d.Rect{}, boundsUnset
	}
	return math2d.Rect{X: x, Y: y, W: w, H: h}, boundsValid
}

func boundsToRect(b core.Bounds) (math2d.Rect, bool) {
	r, st := classifyBounds(b)
	return r, st == boundsValid
}

func rectToBounds(x, y, w, h float32) core.Bounds {
	return core.Bounds{
		Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
		Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

// sanitizeCompositingRect expands r by pad, aligns to integer point bounds,
// clamps dimensions to safe offscreen limits, and ensures the pixel area at
// effScale fits within maxCompositingPixels.
func sanitizeCompositingRect(r math2d.Rect, pad, scale float32) (x0, y0, w, h, effScale float32, ok bool) {
	if !isFinite32(r.X) || !isFinite32(r.Y) || !isFinite32(r.W) || !isFinite32(r.H) || !(r.W > 0) || !(r.H > 0) {
		return 0, 0, 0, 0, 1, false
	}
	p := float64(sanitizeCompositingPadding(pad))
	fx0 := math.Floor(float64(r.X) - p)
	fy0 := math.Floor(float64(r.Y) - p)
	fx1 := math.Ceil(float64(r.X) + float64(r.W) + p)
	fy1 := math.Ceil(float64(r.Y) + float64(r.H) + p)
	if math.IsInf(fx0, 0) || math.IsInf(fy0, 0) || math.IsInf(fx1, 0) || math.IsInf(fy1, 0) {
		return 0, 0, 0, 0, 1, false
	}
	fw := fx1 - fx0
	fh := fy1 - fy0
	if !(fw > 0) || !(fh > 0) || math.IsInf(fw, 0) || math.IsInf(fh, 0) {
		return 0, 0, 0, 0, 1, false
	}
	if fw > maxCompositingDim {
		fw = maxCompositingDim
	}
	if fh > maxCompositingDim {
		fh = maxCompositingDim
	}
	s := float64(sanitizeCompositingScale(scale))
	pw := math.Ceil(fw * s)
	ph := math.Ceil(fh * s)
	if pw*ph > maxCompositingPixels {
		ratio := math.Sqrt(float64(maxCompositingPixels) / (pw * ph))
		s *= ratio
		if s < minCompositingScale {
			s = minCompositingScale
		}
		// Re-check pixel budget after clamping scale.
		for math.Ceil(fw*s)*math.Ceil(fh*s) > maxCompositingPixels && s > 1e-4 {
			s *= 0.9
		}
	}
	if math.Ceil(fw*s) < 1 || math.Ceil(fh*s) < 1 {
		return 0, 0, 0, 0, 1, false
	}
	x0, y0, w, h, effScale = float32(fx0), float32(fy0), float32(fw), float32(fh), float32(s)
	if !isFinite32(x0) || !isFinite32(y0) || !isFinite32(w) || !isFinite32(h) || !(w > 0) || !(h > 0) {
		return 0, 0, 0, 0, 1, false
	}
	return x0, y0, w, h, effScale, true
}

func compositeOffscreenImage(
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

// CanvasGroup isolates its subtree (Items and/or Draw) into a bounded per-frame
// core.OffscreenCanvas at full internal opacity, then composites the result once
// onto the parent core.Drawing with Alpha, Tint, Blend, optional ColorMatrix, or
// custom Shader.
//
// Rendering overlapping sprites or shapes inside a CanvasGroup prevents
// double-blended overlaps where transparent parts intersect.
//
// Its zero value is hidden when placed in a Layer (Visible is false) and uses
// Alpha 1 unless SetAlpha is called. NewCanvasGroup returns a visible
// CanvasGroup with Alpha 1.
type CanvasGroup struct {
	// Draw records custom subtree drawing operations into the offscreen canvas when non-nil.
	Draw func(d *core.Drawing)
	// Items holds child batches, tilemaps, drawables, or nested groups drawn in Z order inside the group.
	Items []Item
	// Bounds optionally fixes the capture rectangle in parent drawing coordinates.
	// When empty (Width <= 0 or Height <= 0), bounds are auto-computed from Items and Draw.
	Bounds core.Bounds
	// Padding expands capture bounds on all four sides in points (clamped to [0, 256]).
	Padding float32
	// Scale sets the backing pixel scale (pixels per point); values <= 0 default to 1.
	Scale float32
	// Alpha is the group's composite opacity in [0, 1]. On a zero-value struct literal
	// without SetAlpha or NewCanvasGroup, 0 defaults to 1.
	Alpha float32
	// Tint multiplies the composited group's RGB and alpha channels.
	// Zero and opaque white leave the group untinted; any other tint with alpha 0 draws nothing.
	Tint core.Color
	// Blend selects how the composited group mixes onto the parent drawing (zero is CompositeSourceOver).
	Blend core.CompositeOp
	// ColorMatrix optionally applies a 4x5 straight-alpha color transform to the composited group.
	ColorMatrix *sprite.ColorMatrix
	// Shader optionally shades the composited group image via Drawing.SetShader (binding
	// the captured offscreen texture as image0). Takes precedence over ColorMatrix when both are set.
	Shader *core.ShaderPaint
	// Z orders the group relative to sibling items when placed in a Layer.
	Z int
	// Y is the vertical baseline coordinate when placed in a SortY Layer.
	Y float32
	// Visible controls whether the group draws when placed in a Layer.
	Visible bool

	alphaSet      bool
	slots         []uint64
	depth         int
	lastTarget    *core.Drawing
	lastTargetOps int
	targetUses    int
	pendingProbe  *probedSubtree
	helper        Layer
}

type probedSubtree struct {
	rect  math2d.Rect
	items []probedDrawable
	draw  *core.Drawing
	ok    bool
}

func nextTargetSlot(d *core.Drawing, lastTarget **core.Drawing, lastOps *int, uses *int) int {
	if *lastTarget == d && len(d.Ops) >= *lastOps {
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

func scopePixelRatio(scope *core.Scope) float32 {
	if scope == nil {
		return 1
	}
	dpr := float32(1)
	scope.Run(func() {
		if env := scope.Env(); env != nil {
			if r := env.PixelRatio(); isFinite32(r) && r > 0 {
				dpr = r
			}
		}
	})
	return dpr
}

// shiftDrawing returns a drawing equivalent to src preceded by Translate(dx, dy)
// without mutating src, when src contains no op-index-bearing Slots or ViewPaints.
func shiftDrawing(src *core.Drawing, dx, dy float32) (*core.Drawing, bool) {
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

// NewCanvasGroup returns a visible CanvasGroup with Alpha 1 and draw as its Draw callback.
func NewCanvasGroup(draw func(d *core.Drawing)) *CanvasGroup {
	return &CanvasGroup{
		Draw:     draw,
		Alpha:    1,
		alphaSet: true,
		Visible:  true,
	}
}

// SetAlpha sets the group's composite opacity in [0, 1] and returns g.
// Calling SetAlpha marks Alpha as explicitly configured so 0 hides the group instead of defaulting to 1.
func (g *CanvasGroup) SetAlpha(alpha float32) *CanvasGroup {
	if g == nil {
		return nil
	}
	g.Alpha = alpha
	g.alphaSet = true
	return g
}

// EffectiveAlpha returns the group's effective opacity in [0, 1].
func (g *CanvasGroup) EffectiveAlpha() float32 {
	if g == nil {
		return 1
	}
	if g.alphaSet {
		return clamp01f32(g.Alpha)
	}
	if g.Alpha == 0 {
		return 1
	}
	return clamp01f32(g.Alpha)
}

// AddBatch appends a sprite batch to the group.
func (g *CanvasGroup) AddBatch(b *sprite.Batch) {
	if g == nil || b == nil {
		return
	}
	g.Items = append(g.Items, Item{Batch: b})
}

// AddTilemap appends a tilemap to the group.
func (g *CanvasGroup) AddTilemap(m *tilemap.Tilemap) {
	if g == nil || m == nil {
		return
	}
	g.Items = append(g.Items, Item{Tilemap: m})
}

// AddTileLayer appends a single tile layer of m to the group.
func (g *CanvasGroup) AddTileLayer(m *tilemap.Tilemap, tl *tilemap.TileLayer) {
	if g == nil || m == nil || tl == nil {
		return
	}
	g.Items = append(g.Items, Item{Tilemap: m, TileLayer: tl})
}

// AddDrawable appends a custom Drawable to the group.
func (g *CanvasGroup) AddDrawable(dr *Drawable) {
	if g == nil || dr == nil {
		return
	}
	g.Items = append(g.Items, Item{Drawable: dr})
}

// AddCanvasGroup appends a nested CanvasGroup to the group.
func (g *CanvasGroup) AddCanvasGroup(child *CanvasGroup) {
	if g == nil || child == nil {
		return
	}
	g.Items = append(g.Items, Item{CanvasGroup: child})
}

// AddCachedGroup appends a nested CachedGroup to the group.
func (g *CanvasGroup) AddCachedGroup(child *CachedGroup) {
	if g == nil || child == nil {
		return
	}
	g.Items = append(g.Items, Item{CachedGroup: child})
}

// AddItem appends an explicit Item to the group.
func (g *CanvasGroup) AddItem(item Item) {
	if g == nil {
		return
	}
	g.Items = append(g.Items, item)
}

// Drawable returns a Drawable adapter that renders g into a Layer or Scene.
func (g *CanvasGroup) Drawable() *Drawable {
	if g == nil {
		return nil
	}
	return &Drawable{
		Draw:    g.Render,
		Z:       g.Z,
		Y:       g.Y,
		Visible: g.Visible,
	}
}

// Render captures g's subtree at full internal opacity into a bounded per-frame
// core.OffscreenCanvas and composites it once onto d.
func (g *CanvasGroup) Render(d *core.Drawing) {
	g.renderWithModulate(d, nil, layerModulate{})
}

func (g *CanvasGroup) ensureSlot(depth int) uint64 {
	for len(g.slots) <= depth {
		g.slots = append(g.slots, allocSceneOffscreenID(sceneCanvasGroupOffscreenIDBase, &nextSceneCanvasGroupOffscreenID))
	}
	return g.slots[depth]
}

func (g *CanvasGroup) renderWithModulate(d *core.Drawing, stats *sprite.DrawCounter, outerMod layerModulate) {
	if g == nil || d == nil {
		return
	}
	if len(g.Items) == 0 && g.Draw == nil {
		return
	}
	var outerTint core.Color
	outerAlpha := float32(1)
	if outerMod.active {
		if outerMod.tinted {
			outerTint = outerMod.tintRGB
		}
		outerAlpha = outerMod.alpha
	}
	tintRGB, alpha, tinted, hidden := combineTintOpacity(outerTint, g.Tint, g.EffectiveAlpha()*outerAlpha)
	if hidden {
		return
	}

	depth := g.depth
	if depth >= maxCompositingNestDepth {
		return
	}
	g.depth = depth + 1
	defer func() { g.depth = depth }()

	var rawRect math2d.Rect
	var probedDraw *core.Drawing
	var probedItems []probedDrawable
	var cleanups []func()
	defer func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}()
	hasRect := false

	switch r, st := classifyBounds(g.Bounds); st {
	case boundsInvalid:
		return
	case boundsValid:
		rawRect = r
		hasRect = true
	default:
		if p := g.pendingProbe; p != nil {
			g.pendingProbe = nil
			rawRect, probedItems, probedDraw, hasRect = p.rect, p.items, p.draw, p.ok
		} else {
			visited := map[any]bool{g: true}
			rawRect, probedItems, probedDraw, hasRect = computeSubtreeBoundsWithProbeDepth(g.Items, g.Draw, depth+1, visited, &cleanups)
		}
	}
	if !hasRect {
		return
	}
	x0, y0, w, h, effScale, ok := sanitizeCompositingRect(rawRect, g.Padding, g.Scale)
	if !ok {
		return
	}

	targetSlot := nextTargetSlot(d, &g.lastTarget, &g.lastTargetOps, &g.targetUses)
	slotID := g.ensureSlot(targetSlot*maxCompositingNestDepth + depth)
	ver := nextSceneCanvasGroupOffscreenVer.Add(1)

	offDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		offDraw.Translate(-x0, -y0)
	}
	g.drawSubtree(offDraw, stats, probedItems, probedDraw)

	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	off := &core.OffscreenCanvas{
		ID:      slotID,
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
	compositeOffscreenImage(d, src, x0, y0, w, h, tintRGB, alpha, tinted, g.Blend, g.ColorMatrix, g.Shader)
}

func (g *CanvasGroup) drawSubtree(dst *core.Drawing, stats *sprite.DrawCounter, probedItems []probedDrawable, probedDraw *core.Drawing) {
	if len(g.Items) > 0 {
		g.helper.Items = g.Items
		g.helper.probedDrawables = probedItems
		g.helper.entries = g.helper.buildDrawEntries(g.helper.entries, nil, false)
		g.helper.drawEntries(dst, g.helper.entries, nil, stats, layerModulate{})
		clear(g.helper.entries)
		g.helper.entries = g.helper.entries[:0]
		g.helper.probedDrawables = nil
		g.helper.Items = nil
	}
	if g.Draw != nil {
		if probedDraw != nil {
			replayDrawing(dst, probedDraw)
		} else {
			g.Draw(dst)
		}
	}
}

func (g *CanvasGroup) contentBounds() (math2d.Rect, bool) {
	return g.contentBoundsDepth(0, make(map[any]bool), nil)
}

func (g *CanvasGroup) contentBoundsDepth(depth int, visited map[any]bool, cleanups *[]func()) (math2d.Rect, bool) {
	if g == nil || (len(g.Items) == 0 && g.Draw == nil) || depth >= maxCompositingNestDepth {
		return math2d.Rect{}, false
	}
	if visited != nil && visited[g] {
		return math2d.Rect{}, false
	}
	switch r, st := classifyBounds(g.Bounds); st {
	case boundsInvalid:
		return math2d.Rect{}, false
	case boundsValid:
		p := sanitizeCompositingPadding(g.Padding)
		return math2d.Rect{X: r.X - p, Y: r.Y - p, W: r.W + 2*p, H: r.H + 2*p}, true
	}
	if visited == nil {
		visited = make(map[any]bool)
	}
	visited[g] = true
	defer delete(visited, g)
	r, pItems, pDraw, ok := computeSubtreeBoundsWithProbeDepth(g.Items, g.Draw, depth+1, visited, cleanups)
	if !ok {
		return math2d.Rect{}, false
	}
	if cleanups != nil {
		g.pendingProbe = &probedSubtree{rect: r, items: pItems, draw: pDraw, ok: true}
		grp := g
		*cleanups = append(*cleanups, func() { grp.pendingProbe = nil })
	}
	p := sanitizeCompositingPadding(g.Padding)
	return math2d.Rect{X: r.X - p, Y: r.Y - p, W: r.W + 2*p, H: r.H + 2*p}, true
}

func computeItemsBoundsWithProbeDepth(items []Item, xform math2d.Affine, depth int, visited map[any]bool, cleanups *[]func()) (math2d.Rect, []probedDrawable, bool) {
	if depth > maxCompositingNestDepth {
		return math2d.Rect{}, nil, false
	}
	var union math2d.Rect
	has := false
	addRect := func(r math2d.Rect) {
		if r.Empty() || !isFinite32(r.X) || !isFinite32(r.Y) || !isFinite32(r.W) || !isFinite32(r.H) {
			return
		}
		if !has {
			union = r
			has = true
		} else {
			union = union.Union(r)
		}
	}

	var probed []probedDrawable
	for _, it := range items {
		if it.Batch != nil {
			r := it.Batch.ContentBounds()
			if !r.Empty() {
				if it.Batch.Filters != nil && it.Batch.Filters.Active() {
					fp := it.Batch.Filters.Padding()
					r.X -= fp.Left
					r.Y -= fp.Top
					r.W += fp.Left + fp.Right
					r.H += fp.Top + fp.Bottom
				}
				addRect(xform.TransformRect(r))
			}
		}
		if it.Tilemap != nil {
			w := float32(it.Tilemap.Width) * it.Tilemap.TileWidth
			h := float32(it.Tilemap.Height) * it.Tilemap.TileHeight
			if w > 0 && h > 0 {
				addRect(xform.TransformRect(math2d.Rect{W: w, H: h}))
			}
		}
		if it.CanvasGroup != nil && it.CanvasGroup.Visible {
			if r, ok := it.CanvasGroup.contentBoundsDepth(depth, visited, cleanups); ok {
				addRect(xform.TransformRect(r))
			}
		}
		if it.CachedGroup != nil && it.CachedGroup.Visible {
			if r, ok := it.CachedGroup.contentBoundsDepth(depth, visited, cleanups); ok {
				addRect(xform.TransformRect(r))
			}
		}
		if it.Drawable != nil && it.Drawable.Visible && it.Drawable.Draw != nil {
			if findProbed(probed, it.Drawable) != nil {
				continue
			}
			p := core.NewDrawing(nil)
			it.Drawable.Draw(p)
			if dr, ok := drawingOpBounds(p); ok {
				addRect(xform.TransformRect(dr))
			}
			if canReplayDrawing(p) {
				probed = append(probed, probedDrawable{drawable: it.Drawable, drawing: p})
			}
		}
	}
	if !has || union.Empty() {
		return math2d.Rect{}, probed, false
	}
	return union, probed, true
}

func computeSubtreeBoundsWithProbeDepth(items []Item, drawFn func(*core.Drawing), depth int, visited map[any]bool, cleanups *[]func()) (math2d.Rect, []probedDrawable, *core.Drawing, bool) {
	union, probedItems, has := computeItemsBoundsWithProbeDepth(items, math2d.Identity(), depth, visited, cleanups)
	var probedDraw *core.Drawing
	if drawFn != nil {
		p := core.NewDrawing(nil)
		drawFn(p)
		if dr, ok := drawingOpBounds(p); ok {
			if !has {
				union = dr
				has = true
			} else {
				union = union.Union(dr)
			}
		}
		if canReplayDrawing(p) {
			probedDraw = p
		}
	}
	if !has || union.Empty() {
		return math2d.Rect{}, probedItems, probedDraw, false
	}
	return union, probedItems, probedDraw, true
}

// CachedGroup renders its subtree (Items and/or Draw) once into a retained
// offscreen texture (*core.OffscreenImage when Scope is non-nil, or a retained
// *core.OffscreenCanvas fallback when Scope is nil) and blits that cached
// texture on subsequent Draw calls without re-invoking the subtree draw
// callback until Invalidate is called or Bounds, Scale, Padding, DPI, or
// ContentVersion change.
//
// Call Release or Close to drop the retained offscreen surface early. Both are
// idempotent, and rendering again after Release lazily re-bakes a fresh texture.
type CachedGroup struct {
	// Scope optionally owns the retained *core.OffscreenImage via Scope.NewOffscreenImage.
	// When nil, CachedGroup retains an internal *core.OffscreenCanvas with identical caching semantics.
	Scope *core.Scope
	// Draw records custom subtree drawing operations when the cache is populated or refreshed.
	Draw func(d *core.Drawing)
	// Items holds child batches, tilemaps, drawables, or nested groups baked into the texture.
	Items []Item
	// Bounds fixes the cached region in parent drawing coordinates. When empty, bounds are
	// auto-computed on first bake (and after Invalidate) from Items and Draw.
	Bounds core.Bounds
	// Padding expands bounds on all four sides in points (clamped to [0, 256]).
	Padding float32
	// Scale sets the backing pixel scale (pixels per point). Values <= 0 default to Scope's
	// display pixel ratio (when Scope is non-nil) or 1.
	Scale float32
	// ContentVersion is an optional caller-managed revision; changing it automatically
	// invalidates the cached texture on the next Render.
	ContentVersion uint64
	// Alpha is the composite opacity in [0, 1] when blitting the cached texture (unset 0 defaults to 1).
	Alpha float32
	// Tint multiplies the blitted texture (zero or opaque white leaves it untinted).
	Tint core.Color
	// Blend selects how the cached texture composites onto the parent drawing.
	Blend core.CompositeOp
	// ColorMatrix optionally applies a 4x5 straight-alpha color transform when blitting.
	ColorMatrix *sprite.ColorMatrix
	// Shader optionally shades the blitted texture via Drawing.SetShader.
	Shader *core.ShaderPaint
	// Z orders the group relative to sibling items when placed in a Layer.
	Z int
	// Y is the vertical baseline coordinate when placed in a SortY Layer.
	Y float32
	// Visible controls whether the group draws when placed in a Layer.
	Visible bool

	alphaSet           bool
	dirty              bool
	hasCache           bool
	offImg             *core.OffscreenImage
	offID              uint64
	cachedOff          *core.OffscreenCanvas
	lastScope          *core.Scope
	lastX, lastY       float32
	lastW, lastH       float32
	lastScale          float32
	lastReqScale       float32
	lastPadding        float32
	lastContentVer     uint64
	lastExplicitBounds bool
	lastVersion        uint64
	lastDepthSort      SortMode
	depth              int
	pendingProbe       *probedSubtree

	pendingX, pendingY float32
	pendingStats       *sprite.DrawCounter
	pendingProbedItems []probedDrawable
	pendingProbedDraw  *core.Drawing
	helper             Layer
}

// NewCachedGroup returns a visible CachedGroup with Alpha 1 owned by scope (which may be nil).
func NewCachedGroup(scope *core.Scope, draw func(d *core.Drawing)) *CachedGroup {
	return &CachedGroup{
		Scope:    scope,
		Draw:     draw,
		Alpha:    1,
		alphaSet: true,
		Visible:  true,
		dirty:    true,
	}
}

// SetAlpha sets the group's composite opacity in [0, 1] and returns g.
func (g *CachedGroup) SetAlpha(alpha float32) *CachedGroup {
	if g == nil {
		return nil
	}
	g.Alpha = alpha
	g.alphaSet = true
	return g
}

// EffectiveAlpha returns the group's effective composite opacity in [0, 1].
func (g *CachedGroup) EffectiveAlpha() float32 {
	if g == nil {
		return 1
	}
	if g.alphaSet {
		return clamp01f32(g.Alpha)
	}
	if g.Alpha == 0 {
		return 1
	}
	return clamp01f32(g.Alpha)
}

// AddBatch appends a sprite batch to the cached group and marks the cache dirty.
func (g *CachedGroup) AddBatch(b *sprite.Batch) {
	if g == nil || b == nil {
		return
	}
	g.Items = append(g.Items, Item{Batch: b})
	g.Invalidate()
}

// AddTilemap appends a tilemap to the cached group and marks the cache dirty.
func (g *CachedGroup) AddTilemap(m *tilemap.Tilemap) {
	if g == nil || m == nil {
		return
	}
	g.Items = append(g.Items, Item{Tilemap: m})
	g.Invalidate()
}

// AddTileLayer appends a single tile layer of m to the cached group and marks the cache dirty.
func (g *CachedGroup) AddTileLayer(m *tilemap.Tilemap, tl *tilemap.TileLayer) {
	if g == nil || m == nil || tl == nil {
		return
	}
	g.Items = append(g.Items, Item{Tilemap: m, TileLayer: tl})
	g.Invalidate()
}

// AddDrawable appends a custom Drawable to the cached group and marks the cache dirty.
func (g *CachedGroup) AddDrawable(dr *Drawable) {
	if g == nil || dr == nil {
		return
	}
	g.Items = append(g.Items, Item{Drawable: dr})
	g.Invalidate()
}

// AddItem appends an explicit Item to the cached group and marks the cache dirty.
func (g *CachedGroup) AddItem(item Item) {
	if g == nil {
		return
	}
	g.Items = append(g.Items, item)
	g.Invalidate()
}

// Drawable returns a Drawable adapter that renders g into a Layer or Scene.
func (g *CachedGroup) Drawable() *Drawable {
	if g == nil {
		return nil
	}
	return &Drawable{
		Draw:    g.Render,
		Z:       g.Z,
		Y:       g.Y,
		Visible: g.Visible,
	}
}

// Invalidate marks the cached texture dirty so the next Render re-records the subtree.
func (g *CachedGroup) Invalidate() {
	if g == nil {
		return
	}
	g.dirty = true
	if g.offImg != nil && !g.offImg.Released() {
		g.offImg.Invalidate()
	}
}

// Release frees the retained offscreen texture (calling core.OffscreenImage.Release
// when Scope-backed). Safe to call multiple times; calling Render afterwards
// lazily creates a new cached texture.
func (g *CachedGroup) Release() {
	if g == nil {
		return
	}
	if g.offImg != nil {
		g.offImg.Release()
		g.offImg = nil
	}
	g.cachedOff = nil
	g.hasCache = false
	g.dirty = true
	g.lastScope = nil
}

// Close is an alias for Release.
func (g *CachedGroup) Close() {
	g.Release()
}

// Cached reports whether g currently holds a live cached offscreen texture.
func (g *CachedGroup) Cached() bool {
	if g == nil || !g.hasCache {
		return false
	}
	if g.offImg != nil {
		return !g.offImg.Released()
	}
	return g.cachedOff != nil
}

// Version returns the revision number of the most recently recorded cached texture,
// or 0 before the first bake.
func (g *CachedGroup) Version() uint64 {
	if g == nil {
		return 0
	}
	if g.offImg != nil {
		return g.offImg.Version()
	}
	return g.lastVersion
}

// OffscreenImage returns the underlying *core.OffscreenImage when Scope-backed and active, or nil.
func (g *CachedGroup) OffscreenImage() *core.OffscreenImage {
	if g == nil {
		return nil
	}
	return g.offImg
}

// Render blits g's cached offscreen texture onto d, baking or re-baking the
// subtree only when dirty or when bounds, scale, padding, DPI, or ContentVersion change.
func (g *CachedGroup) Render(d *core.Drawing) {
	g.renderWithModulate(d, nil, layerModulate{})
}

func (g *CachedGroup) recordCallback(offDraw *core.Drawing) {
	if g.pendingX != 0 || g.pendingY != 0 {
		offDraw.Translate(-g.pendingX, -g.pendingY)
	}
	if len(g.Items) > 0 {
		g.helper.Items = g.Items
		g.helper.probedDrawables = g.pendingProbedItems
		g.helper.entries = g.helper.buildDrawEntries(g.helper.entries, nil, false)
		g.helper.drawEntries(offDraw, g.helper.entries, nil, g.pendingStats, layerModulate{})
		clear(g.helper.entries)
		g.helper.entries = g.helper.entries[:0]
		g.helper.probedDrawables = nil
		g.helper.Items = nil
	}
	if g.Draw != nil {
		if g.pendingProbedDraw != nil {
			replayDrawing(offDraw, g.pendingProbedDraw)
		} else {
			g.Draw(offDraw)
		}
	}
}

func (g *CachedGroup) renderWithModulate(d *core.Drawing, stats *sprite.DrawCounter, outerMod layerModulate) {
	if g == nil || d == nil {
		return
	}
	if len(g.Items) == 0 && g.Draw == nil {
		return
	}
	var outerTint core.Color
	outerAlpha := float32(1)
	if outerMod.active {
		if outerMod.tinted {
			outerTint = outerMod.tintRGB
		}
		outerAlpha = outerMod.alpha
	}
	tintRGB, alpha, tinted, hidden := combineTintOpacity(outerTint, g.Tint, g.EffectiveAlpha()*outerAlpha)
	if hidden {
		return
	}
	if g.depth >= maxCompositingNestDepth {
		return
	}
	g.depth++
	defer func() { g.depth-- }()

	reqScale := g.Scale
	if !isFinite32(reqScale) || reqScale < 0 {
		reqScale = 0
	} else if reqScale > maxCompositingScale {
		reqScale = maxCompositingScale
	}
	pad := sanitizeCompositingPadding(g.Padding)

	explicitRect, explicitState := classifyBounds(g.Bounds)
	if explicitState == boundsInvalid {
		return
	}
	hasExplicit := explicitState == boundsValid
	scopeChanged := g.lastScope != g.Scope
	metaChanged := g.dirty || !g.hasCache || scopeChanged || g.lastContentVer != g.ContentVersion || g.lastReqScale != reqScale || g.lastPadding != pad || g.lastExplicitBounds != hasExplicit
	if g.offImg != nil && g.offImg.Released() {
		metaChanged = true
	}

	budgetReqScale := reqScale
	var dpr float32 = 1
	if g.Scope != nil && reqScale == 0 {
		dpr = scopePixelRatio(g.Scope)
		budgetReqScale = dpr
	}

	var x0, y0, w, h, effScale float32
	var probedItems []probedDrawable
	var probedDraw *core.Drawing
	var cleanups []func()
	defer func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}()

	if hasExplicit {
		var ok bool
		x0, y0, w, h, effScale, ok = sanitizeCompositingRect(explicitRect, pad, budgetReqScale)
		if !ok {
			return
		}
		if g.hasCache && (g.lastX != x0 || g.lastY != y0 || g.lastW != w || g.lastH != h || g.lastScale != effScale) {
			metaChanged = true
		}
	} else if !metaChanged && g.hasCache {
		x0, y0, w, h, effScale = g.lastX, g.lastY, g.lastW, g.lastH, g.lastScale
	} else {
		var rawRect math2d.Rect
		var ok bool
		if p := g.pendingProbe; p != nil {
			g.pendingProbe = nil
			rawRect, probedItems, probedDraw, ok = p.rect, p.items, p.draw, p.ok
		} else {
			visited := map[any]bool{g: true}
			rawRect, probedItems, probedDraw, ok = computeSubtreeBoundsWithProbeDepth(g.Items, g.Draw, g.depth, visited, &cleanups)
		}
		if !ok {
			return
		}
		x0, y0, w, h, effScale, ok = sanitizeCompositingRect(rawRect, pad, budgetReqScale)
		if !ok {
			return
		}
		metaChanged = true
	}

	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	g.pendingX, g.pendingY = x0, y0
	g.pendingStats = stats
	g.pendingProbedItems = probedItems
	g.pendingProbedDraw = probedDraw
	defer func() {
		g.pendingStats = nil
		g.pendingProbedItems = nil
		g.pendingProbedDraw = nil
	}()

	var src core.ImageSource
	if g.Scope != nil {
		// Pass 0 to core.OffscreenImage when reqScale == 0 and full DPR fits within the pixel budget
		// so NSGo tracks live display pixel ratio changes; clamp explicitly when HiDPI would exceed 1<<24 pixels.
		imgScale := float64(effScale)
		if reqScale == 0 && effScale >= dpr-1e-4 {
			imgScale = 0
		}
		if g.offImg == nil || g.offImg.Released() || scopeChanged {
			if g.offImg != nil {
				g.offImg.Release()
				g.offImg = nil
			}
			g.cachedOff = nil
			g.Scope.Run(func() {
				g.offImg = g.Scope.NewOffscreenImage(capSize, imgScale, g.recordCallback)
			})
		} else {
			// Resize is a no-op when size and resolved display scale are unchanged, and marks dirty on DPI/size change.
			g.offImg.Resize(capSize, imgScale)
			if metaChanged {
				g.offImg.Invalidate()
			}
		}
		src = g.offImg.Source()
		g.lastVersion = g.offImg.Version()
	} else {
		if g.offImg != nil {
			g.offImg.Release()
			g.offImg = nil
		}
		if metaChanged || g.cachedOff == nil {
			if g.offID == 0 {
				g.offID = allocSceneOffscreenID(sceneCanvasGroupOffscreenIDBase, &nextSceneCanvasGroupOffscreenID)
			}
			ver := nextSceneCanvasGroupOffscreenVer.Add(1)
			offDraw := core.NewDrawing(nil)
			g.recordCallback(offDraw)
			g.cachedOff = &core.OffscreenCanvas{
				ID:      g.offID,
				Version: ver,
				Size:    capSize,
				Scale:   effScale,
				Drawing: offDraw,
			}
			g.lastVersion = ver
		}
		src = core.ImageSource{
			Offscreen: g.cachedOff,
			Size:      g.cachedOff.Size,
			Version:   g.cachedOff.Version,
		}
	}

	g.dirty = false
	g.hasCache = true
	g.lastScope = g.Scope
	g.lastX, g.lastY, g.lastW, g.lastH = x0, y0, w, h
	g.lastScale = effScale
	g.lastReqScale = reqScale
	g.lastPadding = pad
	g.lastContentVer = g.ContentVersion
	g.lastExplicitBounds = hasExplicit

	compositeOffscreenImage(d, src, x0, y0, w, h, tintRGB, alpha, tinted, g.Blend, g.ColorMatrix, g.Shader)
}

func (g *CachedGroup) contentBounds() (math2d.Rect, bool) {
	return g.contentBoundsDepth(0, make(map[any]bool), nil)
}

func (g *CachedGroup) contentBoundsDepth(depth int, visited map[any]bool, cleanups *[]func()) (math2d.Rect, bool) {
	if g == nil || (len(g.Items) == 0 && g.Draw == nil) || depth >= maxCompositingNestDepth {
		return math2d.Rect{}, false
	}
	if visited != nil && visited[g] {
		return math2d.Rect{}, false
	}
	switch r, st := classifyBounds(g.Bounds); st {
	case boundsInvalid:
		return math2d.Rect{}, false
	case boundsValid:
		p := sanitizeCompositingPadding(g.Padding)
		return math2d.Rect{X: r.X - p, Y: r.Y - p, W: r.W + 2*p, H: r.H + 2*p}, true
	}
	if g.hasCache && !g.dirty {
		return math2d.Rect{X: g.lastX, Y: g.lastY, W: g.lastW, H: g.lastH}, true
	}
	if visited == nil {
		visited = make(map[any]bool)
	}
	visited[g] = true
	defer delete(visited, g)
	r, pItems, pDraw, ok := computeSubtreeBoundsWithProbeDepth(g.Items, g.Draw, depth+1, visited, cleanups)
	if !ok {
		return math2d.Rect{}, false
	}
	if cleanups != nil {
		g.pendingProbe = &probedSubtree{rect: r, items: pItems, draw: pDraw, ok: true}
		grp := g
		*cleanups = append(*cleanups, func() { grp.pendingProbe = nil })
	}
	p := sanitizeCompositingPadding(g.Padding)
	return math2d.Rect{X: r.X - p, Y: r.Y - p, W: r.W + 2*p, H: r.H + 2*p}, true
}

// BackBufferCopyMode selects what region a BackBufferCopy snapshots mid-frame.
type BackBufferCopyMode uint8

const (
	// BackBufferCopyDisabled skips capturing and passes through untouched.
	BackBufferCopyDisabled BackBufferCopyMode = iota
	// BackBufferCopyRect snapshots the explicit Rect (expanded by Padding) in canvas/view coordinates.
	BackBufferCopyRect
	// BackBufferCopyViewport snapshots the full viewport (Scene.Camera dimensions, or prior drawing bounds when unsized).
	BackBufferCopyViewport
)

// BackBufferCopy snapshots all prior drawing in the current frame into a
// bounded per-frame core.OffscreenCanvas, blits it seamlessly back into the
// target drawing, and exposes the captured core.ImageSource via Image() (and
// optional OnCapture callback) to subsequent shaders and drawables in the same
// frame without affecting layers drawn after it.
//
// Add a BackBufferCopy to any Layer via Layer.AddBackBufferCopy (or
// Item{BackBufferCopy: bbc}) at the desired Z position. Multiple BackBufferCopy
// nodes in the same frame use distinct offscreen IDs and chain without overwriting
// earlier captures.
type BackBufferCopy struct {
	// Mode selects whether to skip capture (BackBufferCopyDisabled), capture Rect
	// (BackBufferCopyRect), or capture the full viewport (BackBufferCopyViewport).
	Mode BackBufferCopyMode
	// Rect is the capture rectangle in canvas/view coordinates when Mode is BackBufferCopyRect.
	Rect core.Bounds
	// Padding expands the capture rectangle on all four sides in points (clamped to [0, 256]).
	Padding float32
	// Scale sets the backing pixel scale (pixels per point); values <= 0 default to 1.
	Scale float32
	// OnCapture is optionally called during Draw immediately after the snapshot is
	// captured, receiving the captured ImageSource and its capture bounds.
	OnCapture func(img core.ImageSource, bounds core.Bounds)
	// Z orders the BackBufferCopy relative to sibling items in its Layer.
	Z int
	// Y is the vertical baseline coordinate when its Layer uses SortY.
	Y float32
	// Visible controls whether the BackBufferCopy captures during Draw (false skips capture).
	Visible bool

	lastImage     core.ImageSource
	lastBounds    core.Bounds
	capSlots      []uint64
	passSlots     []uint64
	capLastTarget *core.Drawing
	capLastOps    int
	capTargetUses int
}

// NewBackBufferCopy returns a visible BackBufferCopy configured with mode.
func NewBackBufferCopy(mode BackBufferCopyMode) *BackBufferCopy {
	return &BackBufferCopy{
		Mode:    mode,
		Visible: true,
	}
}

// NewBackBufferCopyRect returns a visible BackBufferCopy in BackBufferCopyRect mode covering rect.
func NewBackBufferCopyRect(rect core.Bounds) *BackBufferCopy {
	return &BackBufferCopy{
		Mode:    BackBufferCopyRect,
		Rect:    rect,
		Visible: true,
	}
}

// Image returns the core.ImageSource captured during the most recent Draw, or an empty ImageSource if none.
func (b *BackBufferCopy) Image() core.ImageSource {
	if b == nil {
		return core.ImageSource{}
	}
	return b.lastImage
}

// CaptureBounds returns the capture rectangle in canvas/view coordinates corresponding to Image().
func (b *BackBufferCopy) CaptureBounds() core.Bounds {
	if b == nil {
		return core.Bounds{}
	}
	return b.lastBounds
}

func (b *BackBufferCopy) active() bool {
	return b != nil && b.Visible && b.Mode != BackBufferCopyDisabled
}

func (b *BackBufferCopy) ensureCapID(useIdx int) uint64 {
	for len(b.capSlots) <= useIdx {
		b.capSlots = append(b.capSlots, allocSceneOffscreenID(sceneBackBufferOffscreenIDBase, &nextSceneBackBufferOffscreenID))
	}
	return b.capSlots[useIdx]
}

func (b *BackBufferCopy) ensurePassID(useIdx int) uint64 {
	for len(b.passSlots) <= useIdx {
		b.passSlots = append(b.passSlots, allocSceneOffscreenID(sceneBackBufferOffscreenIDBase, &nextSceneBackBufferOffscreenID))
	}
	return b.passSlots[useIdx]
}

// Capture runs drawPrior into a bounded offscreen snapshot according to b.Mode,
// blits the prior drawing into d seamlessly, updates Image() and CaptureBounds(),
// and returns the captured core.ImageSource.
func (b *BackBufferCopy) Capture(d *core.Drawing, viewport core.Size, drawPrior func(*core.Drawing)) core.ImageSource {
	if b == nil || d == nil {
		return core.ImageSource{}
	}
	if !b.active() {
		b.lastImage = core.ImageSource{}
		b.lastBounds = core.Bounds{}
		if drawPrior != nil {
			drawPrior(d)
		}
		return core.ImageSource{}
	}
	prior := core.NewDrawing(nil)
	if drawPrior != nil {
		drawPrior(prior)
	}
	useIdx := nextTargetSlot(d, &b.capLastTarget, &b.capLastOps, &b.capTargetUses)
	nextBuf := b.finalizeSegment(d, prior, viewport, useIdx, false)
	_ = nextBuf
	return b.lastImage
}

// finalizeSegment snapshots curBuf for b, blits/chains into either a fresh buffer
// (when hasMore is true) or finalTarget (when hasMore is false), and returns the
// drawing buffer for subsequent items.
func (b *BackBufferCopy) finalizeSegment(
	finalTarget *core.Drawing,
	curBuf *core.Drawing,
	viewport core.Size,
	useIdx int,
	hasMore bool,
) *core.Drawing {
	vw, vh := float32(viewport.Width), float32(viewport.Height)
	hasViewport := isFinite32(vw) && isFinite32(vh) && vw > 0 && vh > 0
	scale := sanitizeCompositingScale(b.Scale)
	pad := sanitizeCompositingPadding(b.Padding)

	var rawRect math2d.Rect
	hasRect := false
	isFullViewport := false

	switch b.Mode {
	case BackBufferCopyViewport:
		if hasViewport {
			rawRect = math2d.Rect{X: 0, Y: 0, W: vw, H: vh}
			hasRect = true
			isFullViewport = true
		} else if dr, ok := drawingOpBounds(curBuf); ok {
			rawRect = dr
			hasRect = true
			isFullViewport = true
		}
	case BackBufferCopyRect:
		if r, ok := boundsToRect(b.Rect); ok {
			rawRect = r
			hasRect = true
		}
	}

	if !hasRect {
		b.lastImage = core.ImageSource{}
		b.lastBounds = core.Bounds{}
		if !hasMore {
			replayOrBlitFallback(finalTarget, curBuf, viewport, b.ensurePassID(useIdx))
			return finalTarget
		}
		return curBuf
	}

	// For BackBufferCopyViewport with an explicit viewport, default padding 0 keeps exact viewport dimensions.
	x0, y0, w, h, effScale, ok := sanitizeCompositingRect(rawRect, pad, scale)
	if !ok {
		b.lastImage = core.ImageSource{}
		b.lastBounds = core.Bounds{}
		if !hasMore {
			replayOrBlitFallback(finalTarget, curBuf, viewport, b.ensurePassID(useIdx))
			return finalTarget
		}
		return curBuf
	}

	ver := nextSceneBackBufferOffscreenVer.Add(1)
	capID := b.ensureCapID(useIdx)
	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}

	if isFullViewport {
		var capDraw *core.Drawing
		if x0 == 0 && y0 == 0 {
			capDraw = curBuf
		} else if shifted, ok := shiftDrawing(curBuf, -x0, -y0); ok {
			capDraw = shifted
		} else if canReplayDrawing(curBuf) {
			capDraw = core.NewDrawing(nil)
			capDraw.Translate(-x0, -y0)
			replayDrawing(capDraw, curBuf)
		} else {
			// Non-replayable drawing with slots/viewpaints: wrap curBuf inside clamped natural bounds.
			capDraw = core.NewDrawing(nil)
			capDraw.Translate(-x0, -y0)
			passID := b.ensurePassID(useIdx)
			if _, _, passW, passH, pScale, pok := sanitizeCompositingRect(math2d.Rect{W: max(w, x0+w), H: max(h, y0+h)}, 0, effScale); pok {
				passSize := core.Size{Width: core.Points(passW), Height: core.Points(passH)}
				passOff := &core.OffscreenCanvas{ID: passID, Version: ver, Size: passSize, Scale: pScale, Drawing: curBuf}
				passSrc := core.ImageSource{Offscreen: passOff, Size: passSize, Version: ver}
				capDraw.DrawImageIn(passSrc, 0, 0, passW, passH)
			}
		}
		off := &core.OffscreenCanvas{
			ID:      capID,
			Version: ver,
			Size:    capSize,
			Scale:   effScale,
			Drawing: capDraw,
		}
		src := core.ImageSource{
			Offscreen: off,
			Size:      capSize,
			Version:   ver,
		}
		b.lastImage = src
		b.lastBounds = rectToBounds(x0, y0, w, h)
		if b.OnCapture != nil {
			b.OnCapture(src, b.lastBounds)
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

	// BackBufferCopyRect: preserve pixels outside (x0, y0, w, h) without double-blending.
	if hasViewport {
		vx0, vy0, vfw, vfh, vScale, vok := sanitizeCompositingRect(math2d.Rect{W: vw, H: vh}, 0, effScale)
		if vok {
			passID := b.ensurePassID(useIdx)
			passSize := core.Size{Width: core.Points(vfw), Height: core.Points(vfh)}
			passOff := &core.OffscreenCanvas{
				ID:      passID,
				Version: ver,
				Size:    passSize,
				Scale:   vScale,
				Drawing: curBuf,
			}
			passSrc := core.ImageSource{
				Offscreen: passOff,
				Size:      passSize,
				Version:   ver,
			}
			rectDraw := core.NewDrawing(nil)
			if x0 != 0 || y0 != 0 {
				rectDraw.Translate(-x0, -y0)
			}
			rectDraw.DrawImageIn(passSrc, vx0, vy0, vfw, vfh)
			rectOff := &core.OffscreenCanvas{
				ID:      capID,
				Version: ver,
				Size:    capSize,
				Scale:   effScale,
				Drawing: rectDraw,
			}
			src := core.ImageSource{
				Offscreen: rectOff,
				Size:      capSize,
				Version:   ver,
			}
			b.lastImage = src
			b.lastBounds = rectToBounds(x0, y0, w, h)
			if b.OnCapture != nil {
				b.OnCapture(src, b.lastBounds)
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

	// Unsized viewport fallback for BackBufferCopyRect.
	if canReplayDrawing(curBuf) {
		rectDraw := core.NewDrawing(nil)
		if x0 != 0 || y0 != 0 {
			rectDraw.Translate(-x0, -y0)
		}
		replayDrawing(rectDraw, curBuf)
		rectOff := &core.OffscreenCanvas{
			ID:      capID,
			Version: ver,
			Size:    capSize,
			Scale:   effScale,
			Drawing: rectDraw,
		}
		src := core.ImageSource{
			Offscreen: rectOff,
			Size:      capSize,
			Version:   ver,
		}
		b.lastImage = src
		b.lastBounds = rectToBounds(x0, y0, w, h)
		if b.OnCapture != nil {
			b.OnCapture(src, b.lastBounds)
		}
		if hasMore {
			return curBuf
		}
		finalTarget.Save()
		replayDrawing(finalTarget, curBuf)
		finalTarget.Restore()
		return finalTarget
	}

	// Non-replayable unsized fallback: wrap curBuf inside a sanitized bounding pass offscreen.
	passRect := math2d.Rect{X: x0, Y: y0, W: w, H: h}
	if dr, ok := drawingOpBounds(curBuf); ok {
		passRect = passRect.Union(dr)
	}
	px0, py0, pw, ph, pScale, pok := sanitizeCompositingRect(passRect, 0, effScale)
	if !pok {
		b.lastImage = core.ImageSource{}
		b.lastBounds = core.Bounds{}
		if !hasMore {
			replayOrBlitFallback(finalTarget, curBuf, viewport, b.ensurePassID(useIdx))
			return finalTarget
		}
		return curBuf
	}
	passID := b.ensurePassID(useIdx)
	var passOff *core.OffscreenCanvas
	var drawPX, drawPY, drawPW, drawPH float32
	if shifted, ok := shiftDrawing(curBuf, -px0, -py0); ok {
		passSize := core.Size{Width: core.Points(pw), Height: core.Points(ph)}
		passOff = &core.OffscreenCanvas{ID: passID, Version: ver, Size: passSize, Scale: pScale, Drawing: shifted}
		drawPX, drawPY, drawPW, drawPH = px0, py0, pw, ph
	} else {
		_, _, natW, natH, natScale, nok := sanitizeCompositingRect(math2d.Rect{W: max(pw, px0+pw), H: max(ph, py0+ph)}, 0, pScale)
		if !nok {
			b.lastImage = core.ImageSource{}
			b.lastBounds = core.Bounds{}
			if !hasMore {
				replayOrBlitFallback(finalTarget, curBuf, viewport, passID)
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
	b.lastImage = src
	b.lastBounds = rectToBounds(x0, y0, w, h)
	if b.OnCapture != nil {
		b.OnCapture(src, b.lastBounds)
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

func replayOrBlitFallback(dst, src *core.Drawing, viewport core.Size, passID uint64) {
	if dst == nil || src == nil || len(src.Ops) == 0 {
		return
	}
	if canReplayDrawing(src) {
		dst.Save()
		replayDrawing(dst, src)
		dst.Restore()
		return
	}
	var rawRect math2d.Rect
	hasRect := false
	vw, vh := float32(viewport.Width), float32(viewport.Height)
	if isFinite32(vw) && isFinite32(vh) && vw > 0 && vh > 0 {
		rawRect = math2d.Rect{W: vw, H: vh}
		hasRect = true
	} else if dr, ok := drawingOpBounds(src); ok {
		rawRect = dr
		hasRect = true
	}
	if !hasRect {
		return
	}
	x0, y0, w, h, effScale, ok := sanitizeCompositingRect(rawRect, 0, 1)
	if !ok {
		return
	}
	ver := nextSceneBackBufferOffscreenVer.Add(1)
	if shifted, ok := shiftDrawing(src, -x0, -y0); ok {
		sz := core.Size{Width: core.Points(w), Height: core.Points(h)}
		off := &core.OffscreenCanvas{ID: passID, Version: ver, Size: sz, Scale: effScale, Drawing: shifted}
		dst.Save()
		dst.SetComposite(core.CompositeSourceOver)
		dst.DrawImageIn(core.ImageSource{Offscreen: off, Size: sz, Version: ver}, x0, y0, w, h)
		dst.Restore()
		return
	}
	_, _, natW, natH, natScale, nok := sanitizeCompositingRect(math2d.Rect{W: max(w, x0+w), H: max(h, y0+h)}, 0, effScale)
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

func (l *Layer) canDraw(sceneTint core.Color) bool {
	if l == nil || !l.Visible {
		return false
	}
	scale := l.EffectiveScale()
	if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
		return false
	}
	_, _, _, hidden := combineTintOpacity(sceneTint, l.Tint, l.EffectiveOpacity())
	return !hidden
}

func (l *Layer) countActiveBackBufferCopies(sceneTint core.Color) int {
	if !l.canDraw(sceneTint) || len(l.Items) == 0 {
		return 0
	}
	n := 0
	for _, it := range l.Items {
		if it.BackBufferCopy != nil && it.BackBufferCopy.active() {
			n++
		}
	}
	return n
}

func (l *Layer) ensureIsolateSlot(idx int) uint64 {
	for len(l.isolateSlots) <= idx {
		l.isolateSlots = append(l.isolateSlots, allocSceneOffscreenID(sceneCanvasGroupOffscreenIDBase, &nextSceneCanvasGroupOffscreenID))
	}
	return l.isolateSlots[idx]
}

func (l *Layer) drawIsolated(d *core.Drawing, cam *tilemap.Camera, stats *sprite.DrawCounter, sceneTint core.Color) {
	scale := l.EffectiveScale()
	if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
		return
	}
	tintRGB, alpha, tinted, hidden := combineTintOpacity(sceneTint, l.Tint, l.EffectiveOpacity())
	if hidden {
		return
	}

	var rawRect math2d.Rect
	var probed []probedDrawable
	hasRect := false
	switch r, st := classifyBounds(l.IsolateBounds); st {
	case boundsInvalid:
		return
	case boundsValid:
		rawRect = r
		hasRect = true
	default:
		rawRect, probed, hasRect = l.filterCaptureBoundsWithProbe(cam)
	}
	if !hasRect {
		return
	}
	pad := l.IsolatePadding
	filterActive := l.Filters != nil && l.Filters.Active()
	contentRect := rawRect
	captureRect := rawRect
	if filterActive {
		fp := l.Filters.Padding()
		captureRect.X -= fp.Left
		captureRect.Y -= fp.Top
		captureRect.W += fp.Left + fp.Right
		captureRect.H += fp.Top + fp.Bottom
	}
	x0, y0, w, h, effScale, ok := sanitizeCompositingRect(captureRect, pad, 1)
	if !ok {
		return
	}

	if len(probed) > 0 {
		l.probedDrawables = probed
		defer func() {
			clear(l.probedDrawables)
			l.probedDrawables = l.probedDrawables[:0]
		}()
	}

	isoSlot := nextTargetSlot(d, &l.isolateLastTarget, &l.isolateLastOps, &l.isolateTargetUses)
	isoID := l.ensureIsolateSlot(isoSlot)
	ver := nextSceneCanvasGroupOffscreenVer.Add(1)

	offDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		offDraw.Translate(-x0, -y0)
	}
	if filterActive {
		l.Filters.Draw(offDraw, contentRect, func(sub *core.Drawing) {
			l.drawWithParallaxMod(sub, cam, stats, layerModulate{})
		})
	} else {
		l.drawWithParallaxMod(offDraw, cam, stats, layerModulate{})
	}

	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	off := &core.OffscreenCanvas{
		ID:      isoID,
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
	compositeOffscreenImage(d, src, x0, y0, w, h, tintRGB, alpha, tinted, l.Blend, l.ColorMatrix, l.Shader)
}

func (l *Layer) drawCachedContent(d *core.Drawing, stats *sprite.DrawCounter, mod layerModulate) {
	if l.texCache == nil {
		l.texCache = &CachedGroup{
			Alpha:    1,
			alphaSet: true,
			Visible:  true,
			dirty:    true,
		}
	}
	cg := l.texCache
	if cg.hasCache && cg.lastDepthSort != l.DepthSort {
		cg.dirty = true
	}
	cg.lastDepthSort = l.DepthSort
	cg.helper.DepthSort = l.DepthSort
	cg.helper.SortKey = l.SortKey
	cg.helper.SpriteSortKey = l.SpriteSortKey
	cg.helper.SortFunc = l.SortFunc
	cg.Scope = l.CacheScope
	cg.Bounds = l.CacheBounds
	cg.Padding = l.CachePadding
	cg.Scale = l.CacheScale
	if l.Mask != nil {
		cg.Blend = core.CompositeSourceOver
	} else {
		cg.Blend = l.Blend
	}
	cg.ColorMatrix = l.ColorMatrix
	cg.Shader = l.Shader
	cg.Items = l.Items
	cg.Draw = nil
	cg.renderWithModulate(d, stats, mod)
}

func (s *Scene) drawWithBackBufferCopies(d *core.Drawing, layers []*Layer, totalCopies int) {
	var viewport core.Size
	if s.Camera != nil && isFinite32(s.Camera.Width) && isFinite32(s.Camera.Height) && s.Camera.Width > 0 && s.Camera.Height > 0 {
		viewport = core.Size{Width: core.Points(s.Camera.Width), Height: core.Points(s.Camera.Height)}
	}
	remaining := totalCopies
	curBuf := core.NewDrawing(nil)
	bbcUses := make(map[*BackBufferCopy]int, totalCopies)

	for _, l := range layers {
		if l == nil || !l.Visible || !layerVisibleForMask(l.VisibilityLayers, s.CullMask) {
			continue
		}
		if l.countActiveBackBufferCopies(s.Tint) == 0 {
			l.drawWithStatsAndTint(curBuf, s.Camera, s.Stats, s.Tint)
			continue
		}
		curBuf = l.drawSegmentedWithBackBufferCopies(curBuf, d, s.Camera, s.Stats, s.Tint, viewport, &remaining, bbcUses, nil)
	}
	if curBuf != d {
		flushID := allocSceneOffscreenID(sceneBackBufferOffscreenIDBase, &nextSceneBackBufferOffscreenID)
		replayOrBlitFallback(d, curBuf, viewport, flushID)
	}
}

func (s *Scene) drawLitWithBackBufferCopies(d *core.Drawing, visible []*Layer, totalCopies int, drawLight func(d *core.Drawing, mask uint32)) {
	var viewport core.Size
	canIsolate := s.Camera != nil && isFinite32(s.Camera.Width) && isFinite32(s.Camera.Height) && s.Camera.Width > 0 && s.Camera.Height > 0
	if canIsolate {
		viewport = core.Size{Width: core.Points(s.Camera.Width), Height: core.Points(s.Camera.Height)}
	}
	remaining := totalCopies
	curBuf := core.NewDrawing(nil)
	bbcUses := make(map[*BackBufferCopy]int, totalCopies)
	drewBelow := false
	runIdx := 0

	for i := 0; i < len(visible); {
		l := visible[i]
		mask := l.EffectiveLightMask()
		if l.Space == SpaceScreen || mask == 0 {
			if l.countActiveBackBufferCopies(s.Tint) > 0 {
				curBuf = l.drawSegmentedWithBackBufferCopies(curBuf, d, s.Camera, s.Stats, s.Tint, viewport, &remaining, bbcUses, nil)
			} else {
				l.drawWithStatsAndTint(curBuf, s.Camera, s.Stats, s.Tint)
			}
			drewBelow = true
			i++
			continue
		}
		if l.countActiveBackBufferCopies(s.Tint) > 0 {
			lightSeg := func(dst *core.Drawing, drawSeg func(*core.Drawing)) {
				if drewBelow && canIsolate {
					s.drawIsolatedLitRunFunc(dst, runIdx, drawSeg, func(ld *core.Drawing) { drawLight(ld, mask) })
				} else {
					drawSeg(dst)
					drawLight(dst, mask)
				}
				drewBelow = true
				runIdx++
			}
			curBuf = l.drawSegmentedWithBackBufferCopies(curBuf, d, s.Camera, s.Stats, s.Tint, viewport, &remaining, bbcUses, lightSeg)
			drewBelow = true
			i++
			continue
		}
		end := i + 1
		for end < len(visible) && visible[end].Space != SpaceScreen && visible[end].EffectiveLightMask() == mask && visible[end].countActiveBackBufferCopies(s.Tint) == 0 {
			end++
		}
		group := visible[i:end]
		drawGroup := func(dst *core.Drawing) {
			for _, gl := range group {
				gl.drawWithStatsAndTint(dst, s.Camera, s.Stats, s.Tint)
			}
		}
		if drewBelow && canIsolate {
			s.drawIsolatedLitRunFunc(curBuf, runIdx, drawGroup, func(ld *core.Drawing) { drawLight(ld, mask) })
		} else {
			drawGroup(curBuf)
			drawLight(curBuf, mask)
		}
		drewBelow = true
		runIdx++
		i = end
	}
	if curBuf != d {
		flushID := allocSceneOffscreenID(sceneBackBufferOffscreenIDBase, &nextSceneBackBufferOffscreenID)
		replayOrBlitFallback(d, curBuf, viewport, flushID)
	}
}

func (s *Scene) drawLitRangeWithBackBufferCopies(d *core.Drawing, visible []*Layer, totalCopies int, splitZ bool, drawLight func(d *core.Drawing, r LitRange)) {
	var viewport core.Size
	canIsolate := s.Camera != nil && isFinite32(s.Camera.Width) && isFinite32(s.Camera.Height) && s.Camera.Width > 0 && s.Camera.Height > 0
	if canIsolate {
		viewport = core.Size{Width: core.Points(s.Camera.Width), Height: core.Points(s.Camera.Height)}
	}
	remaining := totalCopies
	curBuf := core.NewDrawing(nil)
	bbcUses := make(map[*BackBufferCopy]int, totalCopies)
	drewBelow := false
	runIdx := 0

	for i := 0; i < len(visible); {
		l := visible[i]
		mask := l.EffectiveLightMask()
		if l.Space == SpaceScreen || mask == 0 {
			if l.countActiveBackBufferCopies(s.Tint) > 0 {
				curBuf = l.drawSegmentedWithBackBufferCopies(curBuf, d, s.Camera, s.Stats, s.Tint, viewport, &remaining, bbcUses, nil)
			} else {
				l.drawWithStatsAndTint(curBuf, s.Camera, s.Stats, s.Tint)
			}
			drewBelow = true
			i++
			continue
		}
		if !splitZ {
			if l.countActiveBackBufferCopies(s.Tint) > 0 {
				r := LitRange{Mask: mask, Layer: l.Order}
				lightSeg := func(dst *core.Drawing, drawSeg func(*core.Drawing)) {
					if drewBelow && canIsolate {
						s.drawIsolatedLitRunFunc(dst, runIdx, drawSeg, func(ld *core.Drawing) { drawLight(ld, r) })
					} else {
						drawSeg(dst)
						drawLight(dst, r)
					}
					drewBelow = true
					runIdx++
				}
				curBuf = l.drawSegmentedWithBackBufferCopies(curBuf, d, s.Camera, s.Stats, s.Tint, viewport, &remaining, bbcUses, lightSeg)
				drewBelow = true
				i++
				continue
			}
			order := l.Order
			end := i + 1
			for end < len(visible) && visible[end].Space != SpaceScreen && visible[end].EffectiveLightMask() == mask && visible[end].Order == order && visible[end].countActiveBackBufferCopies(s.Tint) == 0 {
				end++
			}
			group := visible[i:end]
			r := LitRange{Mask: mask, Layer: order}
			drawGroup := func(dst *core.Drawing) {
				for _, gl := range group {
					gl.drawWithStatsAndTint(dst, s.Camera, s.Stats, s.Tint)
				}
			}
			if drewBelow && canIsolate {
				s.drawIsolatedLitRunFunc(curBuf, runIdx, drawGroup, func(ld *core.Drawing) { drawLight(ld, r) })
			} else {
				drawGroup(curBuf)
				drawLight(curBuf, r)
			}
			drewBelow = true
			runIdx++
			i = end
			continue
		}

		zs := l.distinctZs()
		if len(zs) == 0 {
			zs = []int{0}
		}
		if l.Filters != nil && l.Filters.Active() && l.countActiveBackBufferCopies(s.Tint) == 0 {
			r := LitRange{Mask: mask, Layer: l.Order}
			if len(zs) == 1 {
				r.HasZ = true
				r.Z = zs[0]
			}
			drawLayer := func(dst *core.Drawing) {
				l.drawWithStatsAndTint(dst, s.Camera, s.Stats, s.Tint)
			}
			if drewBelow && canIsolate {
				s.drawIsolatedLitRunFunc(curBuf, runIdx, drawLayer, func(ld *core.Drawing) { drawLight(ld, r) })
			} else {
				drawLayer(curBuf)
				drawLight(curBuf, r)
			}
			drewBelow = true
			runIdx++
			i++
			continue
		}
		for _, z := range zs {
			r := LitRange{Mask: mask, Layer: l.Order, HasZ: true, Z: z}
			hasZBBC := false
			if l.canDraw(s.Tint) {
				for _, it := range l.Items {
					if it.BackBufferCopy != nil && it.BackBufferCopy.active() && it.z() == z {
						hasZBBC = true
						break
					}
				}
			}
			if hasZBBC {
				orig := l.Items
				filtered := make([]Item, 0, len(orig))
				for _, it := range orig {
					if it.z() == z {
						filtered = append(filtered, it)
					}
				}
				l.Items = filtered
				lightSeg := func(dst *core.Drawing, drawSeg func(*core.Drawing)) {
					if drewBelow && canIsolate {
						s.drawIsolatedLitRunFunc(dst, runIdx, drawSeg, func(ld *core.Drawing) { drawLight(ld, r) })
					} else {
						drawSeg(dst)
						drawLight(dst, r)
					}
					drewBelow = true
					runIdx++
				}
				curBuf = l.drawSegmentedWithBackBufferCopies(curBuf, d, s.Camera, s.Stats, s.Tint, viewport, &remaining, bbcUses, lightSeg)
				l.Items = orig
				drewBelow = true
				continue
			}
			drawSlice := func(dst *core.Drawing) {
				l.drawWithStatsAndTintZ(dst, s.Camera, s.Stats, s.Tint, z)
			}
			if drewBelow && canIsolate {
				s.drawIsolatedLitRunFunc(curBuf, runIdx, drawSlice, func(ld *core.Drawing) { drawLight(ld, r) })
			} else {
				drawSlice(curBuf)
				drawLight(curBuf, r)
			}
			drewBelow = true
			runIdx++
		}
		i++
	}
	if curBuf != d {
		flushID := allocSceneOffscreenID(sceneBackBufferOffscreenIDBase, &nextSceneBackBufferOffscreenID)
		replayOrBlitFallback(d, curBuf, viewport, flushID)
	}
}

func (l *Layer) drawSegmentedWithBackBufferCopies(
	curBuf *core.Drawing,
	finalTarget *core.Drawing,
	cam *tilemap.Camera,
	stats *sprite.DrawCounter,
	sceneTint core.Color,
	viewport core.Size,
	remaining *int,
	bbcUses map[*BackBufferCopy]int,
	lightSegment func(dst *core.Drawing, drawSeg func(*core.Drawing)),
) *core.Drawing {
	scale := l.EffectiveScale()
	if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
		return curBuf
	}
	tintRGB, alpha, tinted, hidden := combineTintOpacity(sceneTint, l.Tint, l.EffectiveOpacity())
	if hidden {
		return curBuf
	}
	mod := layerModulate{
		tintRGB: tintRGB,
		alpha:   alpha,
		tinted:  tinted,
		active:  tinted || alpha < 1,
	}
	if restoreTM := l.pushTilemapModulate(mod); restoreTM != nil {
		defer restoreTM()
	}

	var tmCam *tilemap.Camera
	var pcam tilemap.Camera
	var cc tilemap.Camera
	useWorldCam := l.usesCamera(cam)
	var minCol, maxCol, minRow, maxRow int
	var rx, ry bool
	if useWorldCam {
		pcam = l.parallaxCamera(cam)
		cc = l.contentCamera(pcam, scale)
		tmCam = &cc
		minCol, maxCol, minRow, maxRow, rx, ry = l.RepeatRanges(cc.VisibleBounds())
	}

	allEntries := l.buildDrawEntries(nil, tmCam, true)
	drawSliceRaw := func(dst *core.Drawing, slice []drawEntry) {
		if len(slice) == 0 {
			return
		}
		if useWorldCam {
			dst.Save()
			pcam.Apply(dst)
			if l.Rotation != 0 {
				dst.Rotate(l.Rotation)
			}
			if scale != 1 {
				dst.Scale(scale, scale)
			}
			if !rx && !ry {
				l.drawEntries(dst, slice, tmCam, stats, mod)
			} else {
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
						tileCam := cc
						tileCam.X -= tx
						tileCam.Y -= ty
						if tx != 0 || ty != 0 {
							dst.Save()
							dst.Translate(tx, ty)
						}
						l.drawEntries(dst, slice, &tileCam, stats, mod)
						if tx != 0 || ty != 0 {
							dst.Restore()
						}
					}
				}
			}
			dst.Restore()
			return
		}
		hasXform := l.OffsetX != 0 || l.OffsetY != 0 || l.Rotation != 0 || scale != 1
		if hasXform {
			dst.Save()
			if l.OffsetX != 0 || l.OffsetY != 0 {
				dst.Translate(l.OffsetX, l.OffsetY)
			}
			if l.Rotation != 0 {
				dst.Rotate(l.Rotation)
			}
			if scale != 1 {
				dst.Scale(scale, scale)
			}
		}
		l.drawEntries(dst, slice, nil, stats, mod)
		if hasXform {
			dst.Restore()
		}
	}
	drawSlice := func(dst *core.Drawing, slice []drawEntry) {
		if len(slice) == 0 {
			return
		}
		if lightSegment != nil {
			lightSegment(dst, func(sub *core.Drawing) {
				drawSliceRaw(sub, slice)
			})
			return
		}
		drawSliceRaw(dst, slice)
	}

	segStart := 0
	for i := range allEntries {
		if allEntries[i].kind != entryBackBufferCopy {
			continue
		}
		bbc := allEntries[i].backBuffer
		if !bbc.active() {
			continue
		}
		drawSlice(curBuf, allEntries[segStart:i])
		*remaining--
		useIdx := bbcUses[bbc]
		bbcUses[bbc] = useIdx + 1
		curBuf = bbc.finalizeSegment(finalTarget, curBuf, viewport, useIdx, *remaining > 0)
		segStart = i + 1
	}
	drawSlice(curBuf, allEntries[segStart:])
	clear(l.ysortTiles)
	return curBuf
}
