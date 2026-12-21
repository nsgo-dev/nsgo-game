package text

import (
	"bytes"
	"image"
	imagedraw "image/draw"
	"math"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// TextEffects describes style effects shared by bitmap, SDF, platform and rich text paths.
type TextEffects struct {
	// Outline is the width of an outline around each glyph, in points; 0 draws none.
	Outline float32
	// OutlineColor is the outline's color; 0 draws no outline.
	OutlineColor core.Color
	// Shadow is the offset of a drop shadow from the text, in points.
	Shadow core.Point
	// ShadowColor is the drop shadow's color; 0 draws no shadow.
	ShadowColor core.Color
	// ShadowBlur is the drop shadow's blur radius, in points (platform text only; bitmap shadows are hard).
	ShadowBlur float32
	// Underline draws a line under the text.
	Underline bool
	// Strike draws a line through the text.
	Strike bool
}

// IsZero reports whether e enables no visual text effects.
func (e TextEffects) IsZero() bool {
	return !e.hasOutline() && !e.hasShadow() && !e.Underline && !e.Strike
}

func (e TextEffects) hasOutline() bool {
	return e.Outline > 0 && finite32(e.Outline) && e.OutlineColor&0xff != 0
}

func (e TextEffects) hasShadow() bool {
	if e.ShadowColor&0xff == 0 {
		return false
	}
	dx, dy := float32(e.Shadow.X), float32(e.Shadow.Y)
	if !finite32(dx) || !finite32(dy) {
		return false
	}
	blur := e.ShadowBlur
	if !finite32(blur) || blur < 0 {
		blur = 0
	}
	return dx != 0 || dy != 0 || blur > 0
}

func mergeTextEffects(base, override TextEffects) TextEffects {
	out := base
	if override.Outline > 0 {
		out.Outline = override.Outline
	}
	if override.OutlineColor != 0 {
		out.OutlineColor = override.OutlineColor
	}
	if override.Shadow != (core.Point{}) {
		out.Shadow = override.Shadow
	}
	if override.ShadowColor != 0 {
		out.ShadowColor = override.ShadowColor
	}
	if override.ShadowBlur > 0 {
		out.ShadowBlur = override.ShadowBlur
	}
	if override.Underline {
		out.Underline = true
	}
	if override.Strike {
		out.Strike = true
	}
	return out
}

type lineDecorationMetrics struct {
	underlineY float32
	strikeY    float32
	thickness  float32
}

// bitmapDecorationMetrics derives underline and strikethrough vertical positions
// and thickness from a bitmap or SDF font's line metrics.
func bitmapDecorationMetrics(lineTop, lineHeight, base, scale float32) lineDecorationMetrics {
	lh := lineHeight * scale
	if lh <= 0 {
		lh = 12 * scale
	}
	b := base * scale
	if b <= 0 || b > lh {
		b = lh * 0.8
	}
	thick := max(1, float32(math.Round(float64(lh*0.07))))
	descent := max(0, lh-b)
	baselineY := lineTop + b
	var underlineY float32
	if descent > 0 {
		underlineY = baselineY + max(1, descent*0.35)
		if maxY := lineTop + lh - thick; underlineY > maxY && maxY >= baselineY {
			underlineY = maxY
		}
	} else {
		underlineY = baselineY + 1
	}
	strikeY := baselineY - b*0.35 - thick/2
	return lineDecorationMetrics{
		underlineY: underlineY,
		strikeY:    strikeY,
		thickness:  thick,
	}
}

// platformDecorationMetrics derives underline and strikethrough vertical positions
// and thickness from core.Drawing.TextMetrics.
func platformDecorationMetrics(baselineY, ascent, descent, fontSize float32) lineDecorationMetrics {
	if ascent <= 0 {
		ascent = fontSize * 0.8
	}
	if descent <= 0 {
		descent = fontSize * 0.2
	}
	thick := max(1, float32(math.Round(float64(fontSize*0.07))))
	underlineY := baselineY + max(1, descent*0.4)
	strikeY := baselineY - ascent*0.35 - thick/2
	return lineDecorationMetrics{
		underlineY: underlineY,
		strikeY:    strikeY,
		thickness:  thick,
	}
}

// platformBaselineOffset returns the vertical offset from a FillText anchor y
// to the alphabetic baseline, matching core.Drawing.
func platformBaselineOffset(baseline core.TextBaseline, m core.TextMetrics) float32 {
	switch baseline {
	case core.BaselineTop:
		return m.Ascent
	case core.BaselineHanging:
		return m.Ascent * 0.8
	case core.BaselineMiddle:
		return (m.Ascent - m.Descent) / 2
	case core.BaselineIdeographic, core.BaselineBottom:
		return -m.Descent
	default:
		return 0
	}
}

// --- Bitmap font outline / shadow glyph cache & reusable draw scratch ---

const (
	maxBitmapEffectCacheEntries = 1024
	maxBitmapEffectCacheBytes   = 16 << 20 // 16 MiB bound on cached silhouette RGBA buffers
	maxDecodedPageCacheEntries  = 64
	maxBitmapOutlineRadius      = 64
)

func bitmapOutlineRadius(outlinePts, scale float32) int {
	if !finite32(outlinePts) || !finite32(scale) || outlinePts <= 0 || scale <= 0 {
		return 1
	}
	r := math.Round(float64(outlinePts) / float64(scale))
	if math.IsNaN(r) || r < 1 {
		return 1
	}
	if r > maxBitmapOutlineRadius {
		return maxBitmapOutlineRadius
	}
	return int(r)
}

type bitmapGlyphEffectKey struct {
	r       rune
	page    int
	frame   [4]float32
	radius  int
	color   core.Color
	pixels  *image.RGBA
	version uint64
	dataLen int
	dataPtr *byte
}

type bitmapGlyphEffectEntry struct {
	img core.ImageSource
	pad int
	w   float32
	h   float32
}

type decodedPageKey struct {
	pixels  *image.RGBA
	version uint64
	dataLen int
	dataPtr *byte
}

type bitmapLineSpan struct {
	startX   float32
	width    float32
	topY     float32
	vertical bool
	height   float32
	lineIdx  int
}

type bitmapDrawScratch struct {
	lines          []string
	lineDirs       []l10n.Direction
	lineSoftBreaks []bool
	lineSpans      []bitmapLineSpan
	placements     []GlyphPlacement
	sprites        []sprite.Sprite
	ptrs           []*sprite.Sprite
	batch          sprite.Batch
	pageOrder      []int
	batches        map[int]*sprite.Batch
}

type bitmapDrawCache struct {
	mu           sync.Mutex
	scratchInUse atomic.Bool
	scratch      bitmapDrawScratch
	decodedPages map[decodedPageKey]*image.RGBA
	glyphs       map[bitmapGlyphEffectKey]*bitmapGlyphEffectEntry
	glyphBytes   int
	gradGlyphs   map[bitmapGradientGlyphKey]*bitmapGlyphEffectEntry
	gradBytes    int
}

func (f *Font) ensureDrawCache() *bitmapDrawCache {
	if c := f.drawCache.Load(); c != nil {
		return c
	}
	nc := &bitmapDrawCache{
		decodedPages: make(map[decodedPageKey]*image.RGBA),
		glyphs:       make(map[bitmapGlyphEffectKey]*bitmapGlyphEffectEntry),
		gradGlyphs:   make(map[bitmapGradientGlyphKey]*bitmapGlyphEffectEntry),
	}
	if f.drawCache.CompareAndSwap(nil, nc) {
		return nc
	}
	return f.drawCache.Load()
}

func (c *bitmapDrawCache) acquireScratch() (*bitmapDrawScratch, bool) {
	if c.scratchInUse.CompareAndSwap(false, true) {
		return &c.scratch, true
	}
	return &bitmapDrawScratch{}, false
}

func (c *bitmapDrawCache) releaseScratch(owned bool) {
	if owned {
		c.scratchInUse.Store(false)
	}
}

// cachedEffectGlyphCount reports how many outline/shadow glyph images f currently caches.
func (f *Font) cachedEffectGlyphCount() int {
	if f == nil {
		return 0
	}
	c := f.drawCache.Load()
	if c == nil {
		return 0
	}
	c.mu.Lock()
	n := len(c.glyphs)
	c.mu.Unlock()
	return n
}

// atlasPageRGBALocked resolves atlas's RGBA pixels. Caller must hold c.mu.
func atlasPageRGBALocked(c *bitmapDrawCache, atlas *sprite.Atlas) (*image.RGBA, decodedPageKey, bool) {
	if atlas == nil {
		return nil, decodedPageKey{}, false
	}
	img := atlas.Image
	if img.Pixels == nil && len(img.Data) == 0 {
		return nil, decodedPageKey{}, false
	}
	var dataPtr *byte
	if len(img.Data) > 0 {
		dataPtr = &img.Data[0]
	}
	dk := decodedPageKey{
		pixels:  img.Pixels,
		version: img.Version,
		dataLen: len(img.Data),
		dataPtr: dataPtr,
	}
	if img.Pixels != nil {
		return img.Pixels, dk, true
	}
	if cached, ok := c.decodedPages[dk]; ok {
		return cached, dk, cached != nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(img.Data))
	if err != nil {
		c.decodedPages[dk] = nil
		return nil, dk, false
	}
	var rgba *image.RGBA
	if r, ok := decoded.(*image.RGBA); ok {
		rgba = r
	} else {
		b := decoded.Bounds()
		dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		imagedraw.Draw(dst, dst.Bounds(), decoded, b.Min, imagedraw.Src)
		rgba = dst
	}
	if len(c.decodedPages) >= maxDecodedPageCacheEntries {
		clear(c.decodedPages)
	}
	c.decodedPages[dk] = rgba
	return rgba, dk, true
}

// cachedGlyphSilhouette returns a cached premultiplied image containing glyph g's
// silhouette dilated by radius atlas pixels (0 for a hard shadow) and colored with col.
func (f *Font) cachedGlyphSilhouette(atlas *sprite.Atlas, g Glyph, radius int, col core.Color) (*bitmapGlyphEffectEntry, bool) {
	if atlas == nil || g.Frame.W <= 0 || g.Frame.H <= 0 || col&0xff == 0 {
		return nil, false
	}
	if radius < 0 {
		radius = 0
	} else if radius > maxBitmapOutlineRadius {
		radius = maxBitmapOutlineRadius
	}
	c := f.ensureDrawCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	srcRGBA, dk, ok := atlasPageRGBALocked(c, atlas)
	if !ok {
		return nil, false
	}
	key := bitmapGlyphEffectKey{
		r:       g.ID,
		page:    g.Page,
		frame:   [4]float32{g.Frame.X, g.Frame.Y, g.Frame.W, g.Frame.H},
		radius:  radius,
		color:   col,
		pixels:  dk.pixels,
		version: dk.version,
		dataLen: dk.dataLen,
		dataPtr: dk.dataPtr,
	}
	if entry, hit := c.glyphs[key]; hit {
		return entry, true
	}

	img := rasterizeBitmapGlyphSilhouette(srcRGBA, g.Frame, radius, col)
	entry := &bitmapGlyphEffectEntry{
		img: core.ImageSource{Pixels: img},
		pad: radius,
		w:   float32(img.Rect.Dx()),
		h:   float32(img.Rect.Dy()),
	}
	entryBytes := len(img.Pix)
	if len(c.glyphs) >= maxBitmapEffectCacheEntries || (c.glyphBytes > 0 && c.glyphBytes+entryBytes > maxBitmapEffectCacheBytes) {
		clear(c.glyphs)
		c.glyphBytes = 0
	}
	c.glyphs[key] = entry
	c.glyphBytes += entryBytes
	return entry, true
}

// rasterizeBitmapGlyphSilhouette stamps the glyph frame's alpha mask across all
// offsets within radius (circular disk; all 8 neighbors at radius == 1) and colors
// the resulting silhouette with col (premultiplied RGBA).
func rasterizeBitmapGlyphSilhouette(src *image.RGBA, frame sprite.Frame, radius int, col core.Color) *image.RGBA {
	sb := src.Bounds()
	sx0 := sb.Min.X + int(math.Floor(float64(frame.X)))
	sy0 := sb.Min.Y + int(math.Floor(float64(frame.Y)))
	fw := max(1, int(math.Ceil(float64(frame.W))))
	fh := max(1, int(math.Ceil(float64(frame.H))))

	ow := fw + 2*radius
	oh := fh + 2*radius
	alphaMask := make([]uint8, ow*oh)

	if radius == 0 {
		for y := range fh {
			sy := sy0 + y
			if sy < sb.Min.Y || sy >= sb.Max.Y {
				continue
			}
			for x := range fw {
				sx := sx0 + x
				if sx < sb.Min.X || sx >= sb.Max.X {
					continue
				}
				a := src.Pix[(sy-sb.Min.Y)*src.Stride+(sx-sb.Min.X)*4+3]
				alphaMask[y*ow+x] = a
			}
		}
	} else {
		// Precompute disk offsets (at radius == 1, (1+0.42)^2 = 2.016 covers all 8 neighbors).
		type offset struct{ dx, dy int }
		r2 := (float64(radius) + 0.42) * (float64(radius) + 0.42)
		var offsets []offset
		for dy := -radius; dy <= radius; dy++ {
			for dx := -radius; dx <= radius; dx++ {
				if float64(dx*dx+dy*dy) <= r2 {
					offsets = append(offsets, offset{dx: dx, dy: dy})
				}
			}
		}
		for y := range fh {
			sy := sy0 + y
			if sy < sb.Min.Y || sy >= sb.Max.Y {
				continue
			}
			srcRow := (sy - sb.Min.Y) * src.Stride
			for x := range fw {
				sx := sx0 + x
				if sx < sb.Min.X || sx >= sb.Max.X {
					continue
				}
				a := src.Pix[srcRow+(sx-sb.Min.X)*4+3]
				if a == 0 {
					continue
				}
				cx := x + radius
				cy := y + radius
				for _, off := range offsets {
					nx := cx + off.dx
					ny := cy + off.dy
					idx := ny*ow + nx
					if a > alphaMask[idx] {
						alphaMask[idx] = a
					}
				}
			}
		}
	}

	cr, cg, cb, ca := col.Components()
	dst := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := range oh {
		dRow := y * dst.Stride
		mRow := y * ow
		for x := range ow {
			ma := alphaMask[mRow+x]
			if ma == 0 {
				continue
			}
			a := (float64(ma) / 255.0) * ca
			off := dRow + x*4
			dst.Pix[off+0] = to8(cr * a)
			dst.Pix[off+1] = to8(cg * a)
			dst.Pix[off+2] = to8(cb * a)
			dst.Pix[off+3] = to8(a)
		}
	}
	return dst
}

// bitmapOutlineOffsets returns N offsets (8 directions) for URI-only fallback stamping.
var bitmapOutlineFallbackDirs = [8][2]float32{
	{-1, 0}, {1, 0}, {0, -1}, {0, 1},
	{-0.7071, -0.7071}, {0.7071, -0.7071}, {-0.7071, 0.7071}, {0.7071, 0.7071},
}
