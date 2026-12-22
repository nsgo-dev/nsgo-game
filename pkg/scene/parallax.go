package scene

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// NewParallaxLayer returns a visible SpaceWorld Layer with the given draw order and parallax scroll factors.
//
// Factors of 0 keep the layer fixed against camera translation, 0.5 scrolls at half the camera's speed, 1.0 matches the world camera, and values greater than 1.0 scroll faster for foreground layers.
func NewParallaxLayer(name string, order int, parallaxX, parallaxY float32) *Layer {
	return &Layer{
		Name:         name,
		Space:        SpaceWorld,
		Visible:      true,
		Order:        order,
		ParallaxX:    parallaxX,
		ParallaxY:    parallaxY,
		Opacity:      1,
		Scale:        1,
		LightMask:    1,
		parallaxSet:  true,
		opacitySet:   true,
		scaleSet:     true,
		lightMaskSet: true,
	}
}

// SetParallax sets the layer's horizontal and vertical parallax scroll factors and returns l.
//
// Calling SetParallax marks parallax factors as explicitly configured so zero factors lock an axis instead of defaulting to 1.
func (l *Layer) SetParallax(x, y float32) *Layer {
	if l == nil {
		return nil
	}
	l.ParallaxX = x
	l.ParallaxY = y
	l.parallaxSet = true
	return l
}

// Parallax returns the layer's effective horizontal and vertical parallax scroll factors.
// Unset zero factors on a struct literal report 1, while factors set with NewLayer, NewParallaxLayer or SetParallax are returned verbatim.
func (l *Layer) Parallax() (x, y float32) {
	if l == nil {
		return 1, 1
	}
	return l.parallaxFactors()
}

func (l *Layer) parallaxFactors() (float32, float32) {
	if l.parallaxSet {
		return l.ParallaxX, l.ParallaxY
	}
	px, py := l.ParallaxX, l.ParallaxY
	if px == 0 {
		px = 1
	}
	if py == 0 {
		py = 1
	}
	return px, py
}

// EffectiveFollowViewportScale returns l's effective FollowViewportScale, defaulting to 1 when l is nil or FollowViewportScale is non-positive or non-finite.
func (l *Layer) EffectiveFollowViewportScale() float32 {
	if l == nil || !isFinite32(l.FollowViewportScale) || l.FollowViewportScale <= 0 {
		return 1
	}
	return l.FollowViewportScale
}

// usesCamera reports whether l transforms under cam during Draw and HitTest
// (either a SpaceWorld layer or a SpaceScreen layer with FollowViewport enabled).
func (l *Layer) usesCamera(cam *tilemap.Camera) bool {
	if l == nil || cam == nil {
		return false
	}
	return l.Space == SpaceWorld || (l.Space == SpaceScreen && l.FollowViewport)
}

func clampScrollAxis(v float32, begin, end *float32) float32 {
	if !isFinite32(v) {
		return v
	}
	hasBegin := begin != nil && isFinite32(*begin)
	hasEnd := end != nil && isFinite32(*end)
	if hasBegin && hasEnd {
		if *begin > *end {
			return v
		}
		if v < *begin {
			return *begin
		}
		if v > *end {
			return *end
		}
		return v
	}
	if hasBegin && v < *begin {
		return *begin
	}
	if hasEnd && v > *end {
		return *end
	}
	return v
}

// parallaxCamera returns the effective camera for l under cam, applying parallax factors (or FollowViewportScale on a FollowViewport SpaceScreen layer), OffsetX/OffsetY, scroll clamp bounds (LimitBegin/LimitEnd), IgnoreCameraZoom, and IgnoreCameraRotation.
func (l *Layer) parallaxCamera(cam *tilemap.Camera) tilemap.Camera {
	var pcam tilemap.Camera
	if l.Space == SpaceScreen && l.FollowViewport {
		pcam = cam.Parallax(1, 1)
		pcam.X -= l.OffsetX
		pcam.Y -= l.OffsetY
		pcam.X = clampScrollAxis(pcam.X, l.LimitBeginX, l.LimitEndX)
		pcam.Y = clampScrollAxis(pcam.Y, l.LimitBeginY, l.LimitEndY)
		baseZoom := float32(1)
		if !l.IgnoreCameraZoom && isFinite32(pcam.Zoom) && pcam.Zoom > 0 {
			baseZoom = pcam.Zoom
		}
		pcam.Zoom = baseZoom * l.EffectiveFollowViewportScale()
		if !isFinite32(pcam.Zoom) || pcam.Zoom <= 0 {
			pcam.Zoom = 1
		}
		if l.IgnoreCameraRotation {
			pcam.Rotation = 0
		}
		return pcam
	}
	px, py := l.parallaxFactors()
	pcam = cam.Parallax(px, py)
	pcam.X -= l.OffsetX
	pcam.Y -= l.OffsetY
	pcam.X = clampScrollAxis(pcam.X, l.LimitBeginX, l.LimitEndX)
	pcam.Y = clampScrollAxis(pcam.Y, l.LimitBeginY, l.LimitEndY)
	if l.IgnoreCameraZoom {
		pcam.Zoom = 1
	}
	if l.IgnoreCameraRotation {
		pcam.Rotation = 0
	}
	return pcam
}

// maxRepeatContentSpan bounds how many copies a layer's content bounds may add beyond the view's own repeat cells on each side of an axis, so content far wider than its repeat period cannot stall drawing or hit testing.
const maxRepeatContentSpan = 128

// RepeatRanges returns the inclusive column and row ranges of the copies a SpaceWorld layer draws to cover view, a rectangle in the layer's content space (after parallax, OffsetX/OffsetY, Rotation and Scale), and whether each axis repeats. Copy (col, row) is the layer's content shifted by (col*RepeatWidth, row*RepeatHeight).
//
// The ranges hold every copy whose content overlaps view. The content bounds are the repeat cell [0, RepeatWidth) × [0, RepeatHeight) joined with the bounds of the layer's visible sprites, tilemaps and canvas or cached groups, so content placed anywhere, such as a backdrop centred on the origin, tiles without gaps; a custom Drawable has no bounds and is assumed to lie inside the cell. A layer whose content lies inside the cell gets the cells view touches, and content much wider than its period adds at most 128 copies on each side.
func (l *Layer) RepeatRanges(view core.Bounds) (minCol, maxCol, minRow, maxRow int, repeatX, repeatY bool) {
	if l == nil {
		return 0, 0, 0, 0, false, false
	}
	repeatX = l.RepeatX && l.RepeatWidth > 0 && view.Size.Width > 0
	repeatY = l.RepeatY && l.RepeatHeight > 0 && view.Size.Height > 0
	if !repeatX && !repeatY {
		return 0, 0, 0, 0, false, false
	}
	cb := l.repeatContentBounds()
	if repeatX {
		minX := float64(view.Origin.X)
		minCol, maxCol = repeatAxisRange(minX, minX+float64(view.Size.Width), cb.minX, cb.maxX, float64(l.RepeatWidth))
	}
	if repeatY {
		minY := float64(view.Origin.Y)
		minRow, maxRow = repeatAxisRange(minY, minY+float64(view.Size.Height), cb.minY, cb.maxY, float64(l.RepeatHeight))
	}
	return minCol, maxCol, minRow, maxRow, repeatX, repeatY
}

// repeatAxisRange returns the inclusive range of copy indices along one axis whose content [cMin, cMax], shifted by index*period, overlaps the view [vMin, vMax]. Because cMin <= 0 and cMax >= period, the range always holds the view's own cells floor(vMin/period) through ceil(vMax/period)-1, which is exactly the range when the content lies inside [0, period).
func repeatAxisRange(vMin, vMax, cMin, cMax, period float64) (lo, hi int) {
	cellLo := math.Floor(vMin / period)
	cellHi := math.Max(cellLo, math.Ceil(vMax/period)-1)
	loF := math.Min(math.Floor((vMin-(cMax-period))/period), cellLo)
	hiF := math.Max(math.Ceil((vMax-cMin)/period)-1, cellHi)
	loF = math.Max(loF, cellLo-maxRepeatContentSpan)
	hiF = math.Min(hiF, cellHi+maxRepeatContentSpan)
	return int(loF), int(hiF)
}

// contentBounds accumulates an axis-aligned rectangle in float64.
type contentBounds struct {
	minX, minY, maxX, maxY float64
}

// add grows b to hold the rectangle (x, y, w, h), ignoring empty and non-finite rectangles.
func (b *contentBounds) add(x, y, w, h float32) {
	if !(w > 0) || !(h > 0) || !isFinite32(x) || !isFinite32(y) || !isFinite32(w) || !isFinite32(h) {
		return
	}
	x0, y0 := float64(x), float64(y)
	b.minX = math.Min(b.minX, x0)
	b.minY = math.Min(b.minY, y0)
	b.maxX = math.Max(b.maxX, x0+float64(w))
	b.maxY = math.Max(b.maxY, y0+float64(h))
}

// repeatContentBounds returns the repeat cell [0, RepeatWidth] × [0, RepeatHeight] joined with the content-space bounds of the layer's sprites, tilemaps and compositing groups.
func (l *Layer) repeatContentBounds() contentBounds {
	b := contentBounds{maxX: float64(max(l.RepeatWidth, 0)), maxY: float64(max(l.RepeatHeight, 0))}
	b.addItems(l.Items, 0)
	return b
}

// addItems grows b to hold the visible sprites of items' batches, their tilemaps, and the bounds of their visible canvas and cached groups. Drawables and group Draw callbacks have no bounds short of recording them, so they are skipped.
func (b *contentBounds) addItems(items []Item, depth int) {
	if depth > maxCompositingNestDepth {
		return
	}
	for _, it := range items {
		if it.Batch != nil {
			r := it.Batch.ContentBounds()
			b.add(r.X, r.Y, r.W, r.H)
		}
		if it.Tilemap != nil {
			wb := it.Tilemap.WorldBounds()
			b.add(float32(wb.Origin.X), float32(wb.Origin.Y), float32(wb.Size.Width), float32(wb.Size.Height))
		}
		if g := it.CanvasGroup; g != nil && g.Visible {
			b.addGroup(g.Bounds, g.Padding, g.Items, depth)
		}
		if g := it.CachedGroup; g != nil && g.Visible {
			b.addGroup(g.Bounds, g.Padding, g.Items, depth)
		}
	}
}

// addGroup grows b to hold a group's fixed bounds plus padding, or its items when the bounds are unset.
func (b *contentBounds) addGroup(bounds core.Bounds, padding float32, items []Item, depth int) {
	switch r, st := classifyBounds(bounds); st {
	case boundsValid:
		p := sanitizeCompositingPadding(padding)
		b.add(r.X-p, r.Y-p, r.W+2*p, r.H+2*p)
	case boundsUnset:
		b.addItems(items, depth+1)
	}
}

// contentCamera adjusts pcam into the layer's rotated/scaled content space for repeat range and tilemap culling.
func (l *Layer) contentCamera(pcam tilemap.Camera, scale float32) tilemap.Camera {
	if l.Rotation == 0 && scale == 1 {
		return pcam
	}
	cc := pcam
	rx, ry := float64(pcam.X), float64(pcam.Y)
	if l.Rotation != 0 {
		sn, cs := math.Sincos(float64(-l.Rotation))
		rx, ry = rx*cs-ry*sn, rx*sn+ry*cs
	}
	cc.X = float32(rx / float64(scale))
	cc.Y = float32(ry / float64(scale))
	zoom := pcam.Zoom
	if zoom <= 0 {
		zoom = 1
	}
	cc.Zoom = zoom * float32(math.Abs(float64(scale)))
	cc.Rotation = pcam.Rotation - l.Rotation
	return cc
}

func (l *Layer) drawWithParallax(d *core.Drawing, cam *tilemap.Camera, stats *sprite.DrawCounter, sceneTint core.Color) {
	scale := l.EffectiveScale()
	if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
		return
	}
	tintRGB, alpha, tinted, hidden := combineTintOpacity(sceneTint, l.Tint, l.EffectiveOpacity())
	if hidden {
		return
	}
	mod := layerModulate{
		tintRGB: tintRGB,
		alpha:   alpha,
		tinted:  tinted,
		active:  tinted || alpha < 1,
	}
	l.drawWithParallaxMod(d, cam, stats, mod)
}

func (l *Layer) drawWithParallaxMod(d *core.Drawing, cam *tilemap.Camera, stats *sprite.DrawCounter, mod layerModulate) {
	scale := l.EffectiveScale()
	if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
		return
	}
	if !l.CacheAsTexture {
		if restoreTM := l.pushTilemapModulate(mod); restoreTM != nil {
			defer restoreTM()
		}
	}

	if l.usesCamera(cam) {
		pcam := l.parallaxCamera(cam)
		d.Save()
		pcam.Apply(d)
		if l.Rotation != 0 {
			d.Rotate(l.Rotation)
		}
		if scale != 1 {
			d.Scale(scale, scale)
		}

		cc := l.contentCamera(pcam, scale)
		minCol, maxCol, minRow, maxRow, rx, ry := l.RepeatRanges(cc.VisibleBounds())
		drawWorldContent := func(dst *core.Drawing) {
			if !rx && !ry {
				if l.CacheAsTexture {
					l.drawCachedContent(dst, stats, mod)
				} else {
					l.entries = l.buildDrawEntries(l.entries, &cc, true)
					l.drawEntries(dst, l.entries, &cc, stats, mod)
					clear(l.entries)
					clear(l.ysortTiles)
				}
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
					tileCam := cc
					tileCam.X -= tx
					tileCam.Y -= ty
					if tx != 0 || ty != 0 {
						dst.Save()
						dst.Translate(tx, ty)
					}
					if l.CacheAsTexture {
						l.drawCachedContent(dst, stats, mod)
					} else {
						l.entries = l.buildDrawEntries(l.entries, &tileCam, true)
						l.drawEntries(dst, l.entries, &tileCam, stats, mod)
						clear(l.entries)
						clear(l.ysortTiles)
					}
					if tx != 0 || ty != 0 {
						dst.Restore()
					}
				}
			}
		}
		if l.Mask != nil {
			sprite.DrawMasked(d, *l.Mask, drawWorldContent)
		} else {
			drawWorldContent(d)
		}

		d.Restore()
		return
	}

	hasXform := l.OffsetX != 0 || l.OffsetY != 0 || l.Rotation != 0 || scale != 1
	if hasXform {
		d.Save()
		if l.OffsetX != 0 || l.OffsetY != 0 {
			d.Translate(l.OffsetX, l.OffsetY)
		}
		if l.Rotation != 0 {
			d.Rotate(l.Rotation)
		}
		if scale != 1 {
			d.Scale(scale, scale)
		}
	}
	drawScreenContent := func(dst *core.Drawing) {
		if l.CacheAsTexture {
			l.drawCachedContent(dst, stats, mod)
		} else {
			l.entries = l.buildDrawEntries(l.entries, nil, true)
			l.drawEntries(dst, l.entries, nil, stats, mod)
			clear(l.entries)
			clear(l.ysortTiles)
		}
	}
	if l.Mask != nil {
		sprite.DrawMasked(d, *l.Mask, drawScreenContent)
	} else {
		drawScreenContent(d)
	}
	if hasXform {
		d.Restore()
	}
}
