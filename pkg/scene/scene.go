// Package scene organizes a game into ordered world- and screen-space layers, hit-tests sprites and custom shapes in view coordinates, and manages scene lifecycles, stacks, and transitions.
package scene

import (
	"cmp"
	"slices"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const sceneLitOffscreenIDBase uint64 = (1 << 62) | (1 << 60)

var (
	nextSceneLitOffscreenID  atomic.Uint64
	nextSceneLitOffscreenVer atomic.Uint64
)

// Space names the coordinate system a Layer draws and hit-tests in.
type Space uint8

const (
	// SpaceWorld draws under the Scene's Camera and converts view points to world space for hit testing.
	SpaceWorld Space = iota
	// SpaceScreen draws directly in view coordinates, unaffected by the Scene's Camera.
	SpaceScreen
)

// Drawable is a custom layer item with optional draw, update, hit-test, and input callbacks.
//
// Its zero value is hidden (Visible is false); NewDrawable returns a visible Drawable.
type Drawable struct {
	// Draw records custom drawing operations into d, running between Save and Restore.
	Draw func(d *core.Drawing)
	// Update advances custom state by one fixed step dt when Scene.Update runs.
	Update func(dt time.Duration)
	// Hit reports whether a point in the layer's coordinate space hits this drawable.
	Hit func(p core.Point) bool
	// OnPress runs when Scene.DispatchPress hits this drawable as the topmost target that is not EventPassive or EventNone.
	OnPress func(hit HitResult, ev core.PressEvent)
	// OnTouch runs when Scene.DispatchTouch hits this drawable as the topmost target that is not EventPassive or EventNone.
	OnTouch func(hit HitResult, ev core.TouchEvent)
	// EventMode controls how this drawable participates in pointer hit-testing and PointerDispatcher routing.
	// Zero (EventAuto) is interactive when any input callback or non-auto Cursor is set.
	EventMode EventMode
	// Cursor is the hover or drag cursor hint reported by PointerDispatcher.Cursor when this drawable is active.
	// Zero (core.CursorAuto) inherits from its Layer or falls back to core.CursorDefault.
	Cursor core.Cursor
	// OnPointer runs for every PointerEvent dispatched to this drawable by PointerDispatcher.
	OnPointer func(ev *PointerEvent)
	// OnPointerDown runs when PointerDispatcher delivers a PointerDown event to this drawable.
	OnPointerDown func(ev *PointerEvent)
	// OnPointerUp runs when PointerDispatcher delivers a PointerUp event to this drawable.
	OnPointerUp func(ev *PointerEvent)
	// OnPointerMove runs when PointerDispatcher delivers a PointerMove event to this drawable.
	OnPointerMove func(ev *PointerEvent)
	// OnPointerEnter runs when a pointer enters this drawable.
	OnPointerEnter func(ev *PointerEvent)
	// OnPointerLeave runs when a pointer leaves this drawable.
	OnPointerLeave func(ev *PointerEvent)
	// OnPointerCancel runs when a pointer sequence on this drawable is cancelled.
	OnPointerCancel func(ev *PointerEvent)
	// OnWheel runs when PointerDispatcher delivers a PointerWheel event to this drawable.
	OnWheel func(ev *PointerEvent)
	// Z orders the drawable relative to other items in its layer: a higher Z draws over a lower one.
	Z int
	// Y is the vertical baseline coordinate used when its Layer's DepthSort is SortY (unless overridden by Layer.SortKey).
	Y float32
	// Visible controls whether the drawable is drawn and hit-tested.
	Visible bool
}

// NewDrawable returns a visible Drawable with draw as its Draw callback.
func NewDrawable(draw func(d *core.Drawing)) *Drawable {
	return &Drawable{Draw: draw, Visible: true}
}

// Item is one entry in a Layer: a sprite batch, a tilemap (or single tile layer), a custom Drawable, a CanvasGroup, a CachedGroup, or a BackBufferCopy.
//
// Z orders items within their layer (lowest first, ties keeping slice order). For a Drawable, CanvasGroup, CachedGroup, or BackBufferCopy, a zero Item.Z falls back to the item's own Z so changing it takes effect immediately.
// When Tilemap and TileLayer are both set, only TileLayer is drawn instead of the entire Tilemap.
type Item struct {
	Batch          *sprite.Batch
	Tilemap        *tilemap.Tilemap
	TileLayer      *tilemap.TileLayer
	Drawable       *Drawable
	CanvasGroup    *CanvasGroup
	CachedGroup    *CachedGroup
	BackBufferCopy *BackBufferCopy
	Z              int
}

func (it Item) z() int {
	if it.Z == 0 {
		switch {
		case it.Drawable != nil:
			return it.Drawable.Z
		case it.CanvasGroup != nil:
			return it.CanvasGroup.Z
		case it.CachedGroup != nil:
			return it.CachedGroup.Z
		case it.BackBufferCopy != nil:
			return it.BackBufferCopy.Z
		}
	}
	return it.Z
}

// Layer holds an ordered list of items drawn in either world or screen space.
//
// Its zero value is hidden (Visible is false); NewLayer returns a visible Layer.
type Layer struct {
	// Name identifies the layer for Scene.Layer lookups.
	Name string
	// Space selects whether the layer draws under Scene.Camera (SpaceWorld) or directly in view space (SpaceScreen).
	Space Space
	// Visible controls whether the layer is drawn and hit-tested.
	Visible bool
	// Order sorts layers in a Scene: a higher Order draws over a lower one, ties keeping the Scene.Layers slice order.
	Order int
	// Items are the batches, tilemaps, and custom drawables in the layer.
	Items []Item

	// ParallaxX and ParallaxY scale how fast a SpaceWorld layer scrolls relative to Scene.Camera.
	// On a struct literal without SetParallax/NewLayer/NewParallaxLayer, zero values default to 1.0.
	ParallaxX, ParallaxY float32
	// OffsetX and OffsetY shift the layer's content in layer coordinates.
	OffsetX, OffsetY float32
	// AutoscrollX and AutoscrollY continuously scroll OffsetX and OffsetY in layer points per second when Step or Scene.Update runs.
	// When RepeatX / RepeatY are enabled with positive periods, offsets wrap cleanly into [0, period).
	AutoscrollX, AutoscrollY float32
	// RepeatX and RepeatY tile a SpaceWorld layer seamlessly across the camera's visible region using RepeatWidth and RepeatHeight as periods, wherever its sprites, tilemaps and groups sit in layer space (see RepeatRanges).
	RepeatX, RepeatY bool
	// RepeatWidth and RepeatHeight are the horizontal and vertical repeat periods in layer points when RepeatX / RepeatY are enabled.
	RepeatWidth, RepeatHeight float32
	// IgnoreCameraZoom keeps the camera zoom factor at 1 instead of inheriting Scene.Camera.Zoom (on a FollowViewport layer, FollowViewportScale still applies).
	IgnoreCameraZoom bool
	// IgnoreCameraRotation keeps a SpaceWorld (or FollowViewport) layer unrotated instead of inheriting Scene.Camera.Rotation and trauma shake roll.
	IgnoreCameraRotation bool
	// LimitBeginX and LimitBeginY optionally clamp the minimum parallax scroll coordinate per axis in layer points; nil leaves the lower bound unbounded.
	LimitBeginX, LimitBeginY *float32
	// LimitEndX and LimitEndY optionally clamp the maximum parallax scroll coordinate per axis in layer points; nil leaves the upper bound unbounded.
	LimitEndX, LimitEndY *float32
	// FollowViewport makes a SpaceScreen layer track Scene.Camera's translation, zoom (unless IgnoreCameraZoom), and rotation (unless IgnoreCameraRotation) scaled by FollowViewportScale.
	FollowViewport bool
	// FollowViewportScale scales a FollowViewport SpaceScreen layer's camera zoom and scroll rate; values <= 0 default to 1.
	FollowViewportScale float32
	// Tint multiplies the sRGB and alpha channels of every item drawn in this layer.
	// The zero value and opaque white leave the layer untinted; any other tint with alpha 0 draws nothing.
	Tint core.Color
	// Opacity multiplies the opacity of every item drawn in this layer, in [0, 1].
	// On a struct literal without SetOpacity/NewLayer/NewParallaxLayer, a zero value defaults to 1.0.
	Opacity float32
	// Scale uniformly scales the layer's content about its origin.
	// On a struct literal without SetScale/NewLayer/NewParallaxLayer, a zero value defaults to 1.0.
	Scale float32
	// Rotation rotates the layer's content clockwise in radians about its origin.
	Rotation float32
	// VisibilityLayers is a 32-bit bitmask of visibility layers this layer belongs to; 0 matches every viewport cull mask.
	VisibilityLayers uint32
	// LightMask is a 32-bit bitmask of 2D light masks affecting this layer; 0 marks an unlit layer that DrawLit draws in its place without lighting.
	// On a struct literal without SetLightMask/NewLayer/NewParallaxLayer, a zero value defaults to 1.
	LightMask uint32

	// DepthSort controls how items and sprites within the layer are depth-sorted during Draw and HitTest.
	DepthSort SortMode
	// SortKey optionally supplies a custom depth key for items in SortY (or SortCustom when SortFunc is nil).
	SortKey func(Item) float32
	// SpriteSortKey optionally supplies a custom depth key for sprites in SortY (after Sprite.Z) or SortCustom.
	SpriteSortKey func(*sprite.Sprite) float32
	// SortFunc supplies a custom item comparator when DepthSort is SortCustom.
	SortFunc func(a, b Item) int
	// Filters, if non-nil and active, composites the entire layer into a reusable padded offscreen canvas and runs the 2D filter stack once before drawing into the target drawing. Overlapping sprites and items are isolated as one group so effects such as drop shadow or outer glow apply to the combined silhouette without double-shadowing.
	Filters *sprite.FilterStack
	// Isolate composites the entire layer at full internal opacity into a bounded per-frame core.OffscreenCanvas before applying Layer.Opacity, Layer.Tint, Scene.Tint, Blend, ColorMatrix, or Shader once, preventing double-blended overlaps between overlapping children.
	Isolate bool
	// Blend selects how the layer composites onto the parent drawing (zero is CompositeSourceOver).
	// When Isolate or CacheAsTexture is enabled, Blend applies once to the composited layer; otherwise it sets the drawing's composite mode for the layer's items.
	Blend core.CompositeOp
	// Mask, if set, clips or alpha-masks the layer's drawing and hit-testing in the layer's coordinate space.
	Mask *sprite.Mask
	// ColorMatrix optionally applies a 4x5 straight-alpha color transform when Isolate or CacheAsTexture is enabled.
	ColorMatrix *sprite.ColorMatrix
	// Shader optionally shades an isolated or cached layer via Drawing.SetShader (receiving the captured layer as image0).
	Shader *core.ShaderPaint
	// IsolateBounds optionally fixes the capture rectangle for Isolate; empty auto-computes from the viewport or layer content.
	IsolateBounds core.Bounds
	// IsolatePadding expands Isolate capture bounds on all four sides in points (clamped to [0, 256]).
	IsolatePadding float32
	// CacheAsTexture bakes the layer's local content once into a retained offscreen texture (*core.OffscreenImage when CacheScope is set) and blits that texture on subsequent frames until InvalidateCache is called or bounds/scale change.
	CacheAsTexture bool
	// CacheScope optionally owns the *core.OffscreenImage created when CacheAsTexture is true. When nil, an internal retained *core.OffscreenCanvas is used.
	CacheScope *core.Scope
	// CacheBounds optionally fixes the layer-local region baked when CacheAsTexture is true; empty auto-computes from layer items.
	CacheBounds core.Bounds
	// CachePadding expands CacheAsTexture bounds on all four sides in points (clamped to [0, 256]).
	CachePadding float32
	// CacheScale sets the backing pixel scale for CacheAsTexture (<= 0 defaults to CacheScope's display pixel ratio or 1).
	CacheScale float32
	// EventMode controls how items in this layer participate in pointer hit-testing and PointerDispatcher routing.
	// EventNone skips the entire layer; EventPassive skips the layer's own handlers while allowing its items to receive events.
	EventMode EventMode
	// Cursor sets the default hover/drag cursor for interactive targets in this layer whose own Cursor is core.CursorAuto.
	Cursor core.Cursor
	// OnPointerCapture runs during PhaseCapture before a target in this layer handles a pointer event.
	OnPointerCapture func(ev *PointerEvent)
	// OnPointer runs during PhaseBubble after a target in this layer handles a pointer event (unless propagation was stopped).
	OnPointer func(ev *PointerEvent)

	parallaxSet       bool
	opacitySet        bool
	scaleSet          bool
	lightMaskSet      bool
	isolateSlots      []uint64
	isolateLastTarget *core.Drawing
	isolateLastOps    int
	isolateTargetUses int
	texCache          *CachedGroup
	order             []Item
	itemScratch       []Item
	spriteScratch     []*sprite.Sprite
	entries           []drawEntry
	sortEntries       []drawEntry
	sortKeys          []drawSortKey
	radixA            []drawRadixKey
	radixB            []drawRadixKey
	ysortTiles        []tilemap.YSortTile
	ysortDrawer       tilemap.YSortDrawer
	scratchBatch      sprite.Batch
	scratchSprites    []*sprite.Sprite
	savedSprites      []savedSpriteTint
	savedTileLayers   []savedTileLayerTint
	savedImageLayers  []savedImageLayerTint
	savedObjectLayers []savedObjectLayerTint
	probedDrawables   []probedDrawable
}

// NewLayer returns a visible Layer with the given name, coordinate space, and draw order.
func NewLayer(name string, space Space, order int) *Layer {
	return &Layer{
		Name:         name,
		Space:        space,
		Visible:      true,
		Order:        order,
		ParallaxX:    1,
		ParallaxY:    1,
		Opacity:      1,
		Scale:        1,
		LightMask:    1,
		parallaxSet:  true,
		opacitySet:   true,
		scaleSet:     true,
		lightMaskSet: true,
	}
}

// AddBatch appends a sprite batch to the layer.
func (l *Layer) AddBatch(b *sprite.Batch) {
	if b == nil {
		return
	}
	l.Items = append(l.Items, Item{Batch: b})
}

// AddTilemap appends a tilemap to the layer.
func (l *Layer) AddTilemap(m *tilemap.Tilemap) {
	if m == nil {
		return
	}
	l.Items = append(l.Items, Item{Tilemap: m})
}

// AddTileLayer appends a single TileLayer of m to the layer.
// When layer.YSort is true and the scene Layer uses SortY, its visible tiles join the layer's Y-sorted draw list.
func (l *Layer) AddTileLayer(m *tilemap.Tilemap, layer *tilemap.TileLayer) {
	if m == nil || layer == nil {
		return
	}
	l.Items = append(l.Items, Item{Tilemap: m, TileLayer: layer})
}

// AddDrawable appends a custom Drawable to the layer.
func (l *Layer) AddDrawable(d *Drawable) {
	if d == nil {
		return
	}
	l.Items = append(l.Items, Item{Drawable: d})
}

// AddCanvasGroup appends a CanvasGroup to the layer.
func (l *Layer) AddCanvasGroup(g *CanvasGroup) {
	if g == nil {
		return
	}
	l.Items = append(l.Items, Item{CanvasGroup: g})
}

// AddCachedGroup appends a CachedGroup to the layer.
func (l *Layer) AddCachedGroup(g *CachedGroup) {
	if g == nil {
		return
	}
	l.Items = append(l.Items, Item{CachedGroup: g})
}

// AddBackBufferCopy appends a mid-frame BackBufferCopy marker to the layer.
func (l *Layer) AddBackBufferCopy(b *BackBufferCopy) {
	if b == nil {
		return
	}
	l.Items = append(l.Items, Item{BackBufferCopy: b})
}

// AddItem appends an explicit Item to the layer.
func (l *Layer) AddItem(item Item) {
	l.Items = append(l.Items, item)
}

// InvalidateCache marks l's retained CacheAsTexture surface dirty so the next Draw re-bakes it.
func (l *Layer) InvalidateCache() {
	if l == nil || l.texCache == nil {
		return
	}
	l.texCache.Invalidate()
}

// ReleaseCache releases l's retained CacheAsTexture offscreen image if any. Safe to call multiple times.
func (l *Layer) ReleaseCache() {
	if l == nil || l.texCache == nil {
		return
	}
	l.texCache.Release()
	l.texCache = nil
}

func (l *Layer) sortedItems() []Item {
	l.order = append(l.order[:0], l.Items...)
	slices.SortStableFunc(l.order, func(a, b Item) int {
		return cmp.Compare(a.z(), b.z())
	})
	return l.order
}

func (l *Layer) draw(d *core.Drawing, cam *tilemap.Camera) {
	l.drawWithStatsAndTint(d, cam, nil, 0)
}

// DisposeFilters disposes l.Filters if set, releasing its offscreen target metadata
// and any owned child filter pipelines. Safe to call on a nil Layer or nil Filters.
func (l *Layer) DisposeFilters() {
	if l == nil || l.Filters == nil {
		return
	}
	l.Filters.Dispose()
}

func (l *Layer) drawWithStatsAndTint(d *core.Drawing, cam *tilemap.Camera, stats *sprite.DrawCounter, sceneTint core.Color) {
	if l == nil || !l.Visible || len(l.Items) == 0 {
		return
	}
	if l.Isolate && !l.CacheAsTexture {
		l.drawIsolated(d, cam, stats, sceneTint)
		return
	}
	blended := l.Blend != core.CompositeSourceOver && (!l.CacheAsTexture || l.Mask != nil)
	if blended {
		d.Save()
		d.SetComposite(l.Blend)
		defer d.Restore()
	}
	if l.Filters != nil && l.Filters.Active() {
		scale := l.EffectiveScale()
		if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
			return
		}
		if _, _, _, hidden := combineTintOpacity(sceneTint, l.Tint, l.EffectiveOpacity()); hidden {
			return
		}
		if bounds, probed, ok := l.filterCaptureBoundsWithProbe(cam); ok {
			if len(probed) > 0 {
				l.probedDrawables = probed
				defer func() {
					clear(l.probedDrawables)
					l.probedDrawables = l.probedDrawables[:0]
				}()
			}
			l.Filters.Draw(d, bounds, func(off *core.Drawing) {
				l.drawWithParallax(off, cam, stats, sceneTint)
			})
			return
		}
	}
	l.drawWithParallax(d, cam, stats, sceneTint)
}

func (l *Layer) update(dt time.Duration) {
	if l == nil {
		return
	}
	l.Step(dt)
	if len(l.Items) == 0 {
		return
	}
	items := l.sortedItems()
	defer clear(l.order)
	for i, it := range items {
		if it.Tilemap != nil {
			dup := false
			for j := range i {
				if items[j].Tilemap == it.Tilemap {
					dup = true
					break
				}
			}
			if !dup {
				it.Tilemap.Update(dt)
			}
		}
		if it.Drawable != nil && it.Drawable.Update != nil {
			it.Drawable.Update(dt)
		}
		if it.CanvasGroup != nil && len(it.CanvasGroup.Items) > 0 {
			sub := Layer{Items: it.CanvasGroup.Items}
			sub.update(dt)
		}
		if it.CachedGroup != nil && len(it.CachedGroup.Items) > 0 {
			sub := Layer{Items: it.CachedGroup.Items}
			sub.update(dt)
		}
	}
}

// Scene composes ordered world- and screen-space Layers sharing a 2D Camera.
type Scene struct {
	// Camera transforms SpaceWorld layers during Draw and HitTest; nil leaves world coordinates untransformed.
	Camera *tilemap.Camera
	// Layers are the scene's layers, drawn in stable ascending Layer.Order.
	Layers []*Layer
	// Tint multiplies the sRGB and alpha channels of every layer drawn in the scene.
	// The zero value and opaque white leave the scene untinted; any other tint with alpha 0 draws nothing.
	Tint core.Color
	// CullMask restricts Draw and HitTest to layers matching CullMask (0 includes all layers).
	// SplitScreen sets CullMask per viewport from SplitViewport.CullMask.
	CullMask uint32
	// Stats, when not nil, counts draw submissions and batch-break reasons for every batch, tilemap, and Y-sorted tile drawn by Draw (items with their own Stats keep theirs). Draw adds to Stats and never resets it. Compiled to nothing under -tags release.
	Stats *sprite.DrawCounter

	order      []*Layer
	spriteHits map[*sprite.Sprite]HitOptions
	litOffBase uint64
}

// NewScene returns an empty Scene using cam for its world-space layers.
func NewScene(cam *tilemap.Camera) *Scene {
	return &Scene{Camera: cam}
}

// AddLayer appends l to the scene and returns l.
func (s *Scene) AddLayer(l *Layer) *Layer {
	if l == nil {
		return nil
	}
	s.Layers = append(s.Layers, l)
	return l
}

// Layer returns the first layer named name, or nil if none matches.
func (s *Scene) Layer(name string) *Layer {
	for _, l := range s.Layers {
		if l != nil && l.Name == name {
			return l
		}
	}
	return nil
}

func (s *Scene) sortedLayers() []*Layer {
	s.order = append(s.order[:0], s.Layers...)
	slices.SortStableFunc(s.order, func(a, b *Layer) int {
		var ao, bo int
		if a != nil {
			ao = a.Order
		}
		if b != nil {
			bo = b.Order
		}
		return cmp.Compare(ao, bo)
	})
	return s.order
}

// Update advances the scene's Camera, tilemaps, and custom drawables by dt in layer order.
func (s *Scene) Update(dt time.Duration) {
	if s == nil {
		return
	}
	if s.Camera != nil {
		s.Camera.Update(dt)
	}
	layers := s.sortedLayers()
	defer clear(s.order)
	for _, l := range layers {
		l.update(dt)
	}
}

// ReleaseCaches releases retained CacheAsTexture offscreen images across every layer and cached group item in s (including nested groups).
func (s *Scene) ReleaseCaches() {
	if s == nil {
		return
	}
	visited := make(map[any]bool)
	for _, l := range s.Layers {
		if l == nil {
			continue
		}
		l.ReleaseCache()
		releaseItemCaches(l.Items, visited)
	}
}

func releaseItemCaches(items []Item, visited map[any]bool) {
	for _, it := range items {
		if cg := it.CachedGroup; cg != nil && !visited[cg] {
			visited[cg] = true
			cg.Release()
			releaseItemCaches(cg.Items, visited)
		}
		if g := it.CanvasGroup; g != nil && !visited[g] {
			visited[g] = true
			releaseItemCaches(g.Items, visited)
		}
	}
}

// Draw draws every visible layer in stable ascending Order into d, leaving d's transform and paint state as it found it.
func (s *Scene) Draw(d *core.Drawing) {
	if s == nil || d == nil {
		return
	}
	if s.Tint != 0 && s.Tint&0xff == 0 {
		return
	}
	layers := s.sortedLayers()
	defer clear(s.order)

	totalBBC := 0
	for _, l := range layers {
		if l == nil || !l.Visible || !layerVisibleForMask(l.VisibilityLayers, s.CullMask) {
			continue
		}
		totalBBC += l.countActiveBackBufferCopies(s.Tint)
	}
	if totalBBC > 0 {
		s.drawWithBackBufferCopies(d, layers, totalBBC)
		return
	}

	for _, l := range layers {
		if l == nil || !layerVisibleForMask(l.VisibilityLayers, s.CullMask) {
			continue
		}
		l.drawWithStatsAndTint(d, s.Camera, s.Stats, s.Tint)
	}
}

// LitRange describes the light mask, layer order, and optional item Z value of
// a lighting pass invoked by Scene.DrawLitRange.
type LitRange struct {
	// Mask is the layer's effective 32-bit light mask (always non-zero).
	Mask uint32
	// Layer is the Layer.Order of the layer being lit.
	Layer int
	// HasZ reports whether this pass is scoped to a single Z slice inside the layer.
	HasZ bool
	// Z is the draw Z value of the slice when HasZ is true.
	Z int
}

// DrawLit draws visible layers in order with per-layer 2D lighting partitioned by Layer.EffectiveLightMask. Consecutive world-space layers with the same non-zero mask form a run, and drawLight(d, mask) lights each run right after it draws. Unlit world-space layers (EffectiveLightMask() == 0) and screen-space layers keep their place in the order and are never lit: when unlit content or an earlier run was already drawn, a run is lit in an offscreen surface (when Camera carries positive Width and Height) so the light pass does not darken what lies beneath. When drawLight is nil, DrawLit behaves like Draw.
func (s *Scene) DrawLit(d *core.Drawing, drawLight func(d *core.Drawing, mask uint32)) {
	if s == nil || d == nil {
		return
	}
	if drawLight == nil {
		s.Draw(d)
		return
	}
	if s.Tint != 0 && s.Tint&0xff == 0 {
		return
	}
	layers := s.sortedLayers()
	defer clear(s.order)

	var visible []*Layer
	totalBBC := 0
	for _, l := range layers {
		if l == nil || !l.Visible || !layerVisibleForMask(l.VisibilityLayers, s.CullMask) {
			continue
		}
		visible = append(visible, l)
		totalBBC += l.countActiveBackBufferCopies(s.Tint)
	}
	if totalBBC > 0 {
		s.drawLitWithBackBufferCopies(d, visible, totalBBC, drawLight)
		return
	}

	canIsolate := s.Camera != nil && s.Camera.Width > 0 && s.Camera.Height > 0
	drewBelow := false
	runIdx := 0
	for i := 0; i < len(visible); {
		l := visible[i]
		mask := l.EffectiveLightMask()
		if l.Space == SpaceScreen || mask == 0 {
			l.drawWithStatsAndTint(d, s.Camera, s.Stats, s.Tint)
			drewBelow = true
			i++
			continue
		}
		end := i + 1
		for end < len(visible) && visible[end].Space != SpaceScreen && visible[end].EffectiveLightMask() == mask {
			end++
		}
		group := visible[i:end]
		drawGroup := func(dst *core.Drawing) {
			for _, gl := range group {
				gl.drawWithStatsAndTint(dst, s.Camera, s.Stats, s.Tint)
			}
		}
		if drewBelow && canIsolate {
			s.drawIsolatedLitRunFunc(d, runIdx, drawGroup, func(dst *core.Drawing) { drawLight(dst, mask) })
		} else {
			drawGroup(d)
			drawLight(d, mask)
		}
		drewBelow = true
		runIdx++
		i = end
	}
}

// DrawLitRange draws visible layers in order with per-layer and optional per-Z
// 2D lighting so lights with layer-order or Z range bounds affect only matching
// layers and items.
//
// When splitZ is false, consecutive world-space layers sharing both
// EffectiveLightMask() and Order form a run and drawLight receives
// LitRange{Mask, Layer}. When splitZ is true, each lit world-space layer is
// split into ascending Z slices (by Item.Z / Drawable.Z, or Sprite.Z when a
// Batch item's Z is 0 and its Batch.Filters is inactive) and drawLight receives
// LitRange{Mask, Layer, HasZ: true, Z} for each slice. A layer with an active
// Layer.Filters is captured once as a single composite rather than split per Z
// (passing HasZ: true only when every item on the layer shares one Z, and
// HasZ: false otherwise); likewise a Batch with an active Batch.Filters stays
// intact at Item.Z. Unlit world-space layers (EffectiveLightMask() == 0) and
// screen-space layers keep their place in the order and are never lit. When
// drawLight is nil, DrawLitRange behaves like Draw.
func (s *Scene) DrawLitRange(d *core.Drawing, splitZ bool, drawLight func(d *core.Drawing, r LitRange)) {
	if s == nil || d == nil {
		return
	}
	if drawLight == nil {
		s.Draw(d)
		return
	}
	if s.Tint != 0 && s.Tint&0xff == 0 {
		return
	}
	layers := s.sortedLayers()
	defer clear(s.order)

	var visible []*Layer
	totalBBC := 0
	for _, l := range layers {
		if l == nil || !l.Visible || !layerVisibleForMask(l.VisibilityLayers, s.CullMask) {
			continue
		}
		visible = append(visible, l)
		totalBBC += l.countActiveBackBufferCopies(s.Tint)
	}
	if totalBBC > 0 {
		s.drawLitRangeWithBackBufferCopies(d, visible, totalBBC, splitZ, drawLight)
		return
	}

	canIsolate := s.Camera != nil && s.Camera.Width > 0 && s.Camera.Height > 0
	drewBelow := false
	runIdx := 0
	for i := 0; i < len(visible); {
		l := visible[i]
		mask := l.EffectiveLightMask()
		if l.Space == SpaceScreen || mask == 0 {
			l.drawWithStatsAndTint(d, s.Camera, s.Stats, s.Tint)
			drewBelow = true
			i++
			continue
		}
		if !splitZ {
			order := l.Order
			end := i + 1
			for end < len(visible) && visible[end].Space != SpaceScreen && visible[end].EffectiveLightMask() == mask && visible[end].Order == order {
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
				s.drawIsolatedLitRunFunc(d, runIdx, drawGroup, func(dst *core.Drawing) { drawLight(dst, r) })
			} else {
				drawGroup(d)
				drawLight(d, r)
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
		if l.Filters != nil && l.Filters.Active() {
			r := LitRange{Mask: mask, Layer: l.Order}
			if len(zs) == 1 {
				r.HasZ = true
				r.Z = zs[0]
			}
			drawLayer := func(dst *core.Drawing) {
				l.drawWithStatsAndTint(dst, s.Camera, s.Stats, s.Tint)
			}
			if drewBelow && canIsolate {
				s.drawIsolatedLitRunFunc(d, runIdx, drawLayer, func(dst *core.Drawing) { drawLight(dst, r) })
			} else {
				drawLayer(d)
				drawLight(d, r)
			}
			drewBelow = true
			runIdx++
			i++
			continue
		}
		for _, z := range zs {
			r := LitRange{Mask: mask, Layer: l.Order, HasZ: true, Z: z}
			drawSlice := func(dst *core.Drawing) {
				l.drawWithStatsAndTintZ(dst, s.Camera, s.Stats, s.Tint, z)
			}
			if drewBelow && canIsolate {
				s.drawIsolatedLitRunFunc(d, runIdx, drawSlice, func(dst *core.Drawing) { drawLight(dst, r) })
			} else {
				drawSlice(d)
				drawLight(d, r)
			}
			drewBelow = true
			runIdx++
		}
		i++
	}
}

func (l *Layer) distinctZs() []int {
	if l == nil || len(l.Items) == 0 {
		return nil
	}
	var zs []int
	for _, it := range l.Items {
		if it.Tilemap != nil {
			zs = append(zs, it.z())
		}
		if it.Batch != nil {
			if it.Z != 0 || len(it.Batch.Sprites) == 0 || (it.Batch.Filters != nil && it.Batch.Filters.Active()) {
				zs = append(zs, it.Z)
			} else {
				added := false
				for _, sp := range it.Batch.Sprites {
					if sp != nil {
						zs = append(zs, sp.Z)
						added = true
					}
				}
				if !added {
					zs = append(zs, 0)
				}
			}
		}
		if it.Drawable != nil {
			zs = append(zs, it.z())
		}
		if it.CanvasGroup != nil || it.CachedGroup != nil || it.BackBufferCopy != nil {
			zs = append(zs, it.z())
		}
	}
	if len(zs) <= 1 {
		return zs
	}
	slices.Sort(zs)
	return slices.Compact(zs)
}

func (l *Layer) drawWithStatsAndTintZ(d *core.Drawing, cam *tilemap.Camera, stats *sprite.DrawCounter, sceneTint core.Color, targetZ int) {
	if l == nil || !l.Visible || len(l.Items) == 0 {
		return
	}
	filtered := make([]Item, 0, len(l.Items))
	for _, it := range l.Items {
		var out Item
		out.Z = it.Z
		keep := false
		if it.Tilemap != nil && it.z() == targetZ {
			out.Tilemap = it.Tilemap
			out.TileLayer = it.TileLayer
			keep = true
		}
		if it.Drawable != nil && it.z() == targetZ {
			out.Drawable = it.Drawable
			keep = true
		}
		if it.CanvasGroup != nil && it.z() == targetZ {
			out.CanvasGroup = it.CanvasGroup
			keep = true
		}
		if it.CachedGroup != nil && it.z() == targetZ {
			out.CachedGroup = it.CachedGroup
			keep = true
		}
		if it.BackBufferCopy != nil && it.z() == targetZ {
			out.BackBufferCopy = it.BackBufferCopy
			keep = true
		}
		if it.Batch != nil {
			if it.Z != 0 || (it.Batch.Filters != nil && it.Batch.Filters.Active()) {
				if it.Z == targetZ {
					out.Batch = it.Batch
					keep = true
				}
			} else {
				allMatch := true
				matchCount := 0
				for _, sp := range it.Batch.Sprites {
					if sp == nil {
						continue
					}
					if sp.Z == targetZ {
						matchCount++
					} else {
						allMatch = false
					}
				}
				if matchCount > 0 {
					if allMatch {
						out.Batch = it.Batch
					} else {
						cp := sprite.Batch{
							Stats:         it.Batch.Stats,
							Atlas:         it.Batch.Atlas,
							Sprites:       make([]*sprite.Sprite, 0, matchCount),
							Mask:          it.Batch.Mask,
							Shader:        it.Batch.Shader,
							ColorMatrix:   it.Batch.ColorMatrix,
							ReduceFlashes: it.Batch.ReduceFlashes,
							Alpha:         it.Batch.Alpha,
						}
						for _, sp := range it.Batch.Sprites {
							if sp != nil && sp.Z == targetZ {
								cp.Sprites = append(cp.Sprites, sp)
							}
						}
						out.Batch = &cp
					}
					keep = true
				}
			}
		}
		if keep {
			filtered = append(filtered, out)
		}
	}
	if len(filtered) == 0 {
		return
	}
	orig := l.Items
	l.Items = filtered
	defer func() { l.Items = orig }()
	l.drawWithStatsAndTint(d, cam, stats, sceneTint)
}

func (s *Scene) drawIsolatedLitRunFunc(d *core.Drawing, runIdx int, drawGroup, drawLight func(dst *core.Drawing)) {
	vw, vh := s.Camera.Width, s.Camera.Height
	size := core.Size{Width: core.Points(vw), Height: core.Points(vh)}
	if s.litOffBase == 0 {
		s.litOffBase = sceneLitOffscreenIDBase | nextSceneLitOffscreenID.Add(1)
	}
	ver := nextSceneLitOffscreenVer.Add(1)
	const litOffIDMask = (uint64(1) << 60) - 1
	prefix := s.litOffBase &^ litOffIDMask
	layerID := prefix | ((s.litOffBase ^ (uint64(runIdx)*0x9e3779b97f4a7c15 + 1)) & litOffIDMask)
	litID := prefix | ((s.litOffBase ^ (uint64(runIdx)*0x9e3779b97f4a7c15 + 2)) & litOffIDMask)

	layerDraw := core.NewDrawing(nil)
	drawGroup(layerDraw)
	layerOff := &core.OffscreenCanvas{ID: layerID, Version: ver, Size: size, Scale: 1, Drawing: layerDraw}
	layerSrc := core.ImageSource{Offscreen: layerOff, Size: size, Version: ver}

	litDraw := core.NewDrawing(nil)
	litDraw.SetComposite(core.CompositeSourceOver)
	litDraw.SetFillColor(core.Color(0x000000ff))
	litDraw.FillRect(0, 0, vw, vh)
	litDraw.DrawImageIn(layerSrc, 0, 0, vw, vh)
	drawLight(litDraw)
	litDraw.SetComposite(core.CompositeDestinationIn)
	litDraw.DrawImageIn(layerSrc, 0, 0, vw, vh)

	litOff := &core.OffscreenCanvas{ID: litID, Version: ver, Size: size, Scale: 1, Drawing: litDraw}
	litSrc := core.ImageSource{Offscreen: litOff, Size: size, Version: ver}
	d.Save()
	d.SetComposite(core.CompositeSourceOver)
	d.DrawImageIn(litSrc, 0, 0, vw, vh)
	d.Restore()
}
