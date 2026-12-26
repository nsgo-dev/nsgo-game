package scene

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const opaqueWhite = core.Color(0xffffffff)

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func clamp01f32(v float32) float32 {
	if !isFinite32(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func layerVisibleForMask(layerMask, cullMask uint32) bool {
	return cullMask == 0 || layerMask == 0 || (layerMask&cullMask) != 0
}

func multiplyColorRGBA(a, b core.Color) core.Color {
	ar, ag, ab, aa := uint32(a>>24&0xff), uint32(a>>16&0xff), uint32(a>>8&0xff), uint32(a&0xff)
	br, bg, bb, ba := uint32(b>>24&0xff), uint32(b>>16&0xff), uint32(b>>8&0xff), uint32(b&0xff)
	return core.Color(((ar*br+127)/255)<<24 | ((ag*bg+127)/255)<<16 | ((ab*bb+127)/255)<<8 | (aa*ba+127)/255)
}

// combineTintOpacity composes sceneTint, layerTint, and layerOpacity into an opaque RGB tint and scalar alpha.
// hidden is true when the combined result draws nothing (zero opacity or non-zero transparent tint).
func combineTintOpacity(sceneTint, layerTint core.Color, layerOpacity float32) (tintRGB core.Color, alpha float32, tinted bool, hidden bool) {
	if !isFinite32(layerOpacity) {
		return 0, 0, false, true
	}
	alpha = clamp01f32(layerOpacity)
	if alpha <= 0 {
		return 0, 0, false, true
	}
	c := opaqueWhite
	if sceneTint != 0 {
		if sceneTint&0xff == 0 {
			return 0, 0, false, true
		}
		c = multiplyColorRGBA(c, sceneTint)
	}
	if layerTint != 0 {
		if layerTint&0xff == 0 {
			return 0, 0, false, true
		}
		c = multiplyColorRGBA(c, layerTint)
	}
	alpha *= float32(c&0xff) / 255
	if alpha <= 0 {
		return 0, 0, false, true
	}
	rgb := c | 0xff
	return rgb, alpha, rgb != opaqueWhite, false
}

// SetOpacity sets the layer's opacity in [0, 1] and returns l.
// Calling SetOpacity marks opacity as explicitly configured so 0 hides the layer instead of defaulting to 1.
func (l *Layer) SetOpacity(opacity float32) *Layer {
	if l == nil {
		return nil
	}
	l.Opacity = opacity
	l.opacitySet = true
	return l
}

// EffectiveOpacity returns the layer's effective opacity in [0, 1].
// An unset zero Opacity on a struct literal defaults to 1, while values set with NewLayer, NewParallaxLayer, or SetOpacity are respected verbatim (clamped to [0, 1]).
func (l *Layer) EffectiveOpacity() float32 {
	if l == nil {
		return 1
	}
	if l.opacitySet {
		return clamp01f32(l.Opacity)
	}
	if l.Opacity == 0 {
		return 1
	}
	return clamp01f32(l.Opacity)
}

// SetScale sets the layer's uniform scale factor and returns l.
// Calling SetScale marks scale as explicitly configured so 0 collapses the layer instead of defaulting to 1.
func (l *Layer) SetScale(scale float32) *Layer {
	if l == nil {
		return nil
	}
	l.Scale = scale
	l.scaleSet = true
	return l
}

// EffectiveScale returns the layer's effective uniform scale factor.
// An unset zero Scale on a struct literal defaults to 1, while values set with NewLayer, NewParallaxLayer, or SetScale are returned verbatim.
func (l *Layer) EffectiveScale() float32 {
	if l == nil {
		return 1
	}
	if l.scaleSet {
		return l.Scale
	}
	if l.Scale == 0 {
		return 1
	}
	return l.Scale
}

// SetLightMask sets the layer's 32-bit 2D light mask and returns l.
// Calling SetLightMask(0) explicitly marks the layer unlit so DrawLit draws it in place without lighting instead of defaulting to bit 0 (1).
func (l *Layer) SetLightMask(mask uint32) *Layer {
	if l == nil {
		return nil
	}
	l.LightMask = mask
	l.lightMaskSet = true
	return l
}

// EffectiveLightMask returns the layer's effective 32-bit 2D light mask.
// An unset zero LightMask on a struct literal defaults to 1 (bit 0), while values set with NewLayer, NewParallaxLayer, or SetLightMask are returned verbatim (0 = unlit).
func (l *Layer) EffectiveLightMask() uint32 {
	if l == nil {
		return 1
	}
	if l.lightMaskSet {
		return l.LightMask
	}
	if l.LightMask == 0 {
		return 1
	}
	return l.LightMask
}

// Step advances the layer's OffsetX and OffsetY by AutoscrollX and AutoscrollY over dt.
// When RepeatX (or RepeatY) is enabled with a positive finite RepeatWidth (or RepeatHeight),
// the scrolled offset wraps cleanly into [0, period). Non-positive dt and non-finite speeds or offsets are ignored.
func (l *Layer) Step(dt time.Duration) {
	if l == nil || dt <= 0 {
		return
	}
	sec := dt.Seconds()
	if l.AutoscrollX != 0 && isFinite32(l.AutoscrollX) && isFinite32(l.OffsetX) {
		next := float64(l.OffsetX) + float64(l.AutoscrollX)*sec
		if !math.IsNaN(next) && !math.IsInf(next, 0) {
			if l.RepeatX && isFinite32(l.RepeatWidth) && l.RepeatWidth > 0 {
				l.OffsetX = wrapOffset(next, float64(l.RepeatWidth))
			} else if isFinite32(float32(next)) {
				l.OffsetX = float32(next)
			}
		}
	}
	if l.AutoscrollY != 0 && isFinite32(l.AutoscrollY) && isFinite32(l.OffsetY) {
		next := float64(l.OffsetY) + float64(l.AutoscrollY)*sec
		if !math.IsNaN(next) && !math.IsInf(next, 0) {
			if l.RepeatY && isFinite32(l.RepeatHeight) && l.RepeatHeight > 0 {
				l.OffsetY = wrapOffset(next, float64(l.RepeatHeight))
			} else if isFinite32(float32(next)) {
				l.OffsetY = float32(next)
			}
		}
	}
}

func wrapOffset(v, period float64) float32 {
	w := math.Mod(v, period)
	if w < 0 {
		w += period
	}
	out := float32(w)
	if out >= float32(period) || out < 0 {
		out = 0
	}
	return out
}

type savedSpriteTint struct {
	sp    *sprite.Sprite
	alpha float32
	tint  core.Color
}

type savedTileLayerTint struct {
	tl      *tilemap.TileLayer
	opacity float32
	tint    core.Color
	tinted  bool
}

type savedImageLayerTint struct {
	il      *tilemap.ImageLayer
	opacity float32
	tint    core.Color
	tinted  bool
}

type savedObjectLayerTint struct {
	ol      *tilemap.ObjectLayer
	opacity float32
	tint    core.Color
	tinted  bool
}

type layerModulate struct {
	tintRGB core.Color
	alpha   float32
	tinted  bool
	active  bool
}

func (m layerModulate) applySprite(sp *sprite.Sprite) (float32, core.Color) {
	origAlpha, origTint := sp.Alpha, sp.Tint
	sp.Alpha *= m.alpha
	if m.tinted {
		if sp.Tint == 0 {
			sp.Tint = m.tintRGB
		} else if sp.Tint&0xff == 0 {
			sp.Alpha = 0
		} else {
			sp.Tint = multiplyColorRGBA(sp.Tint, m.tintRGB)
		}
	}
	return origAlpha, origTint
}

func (l *Layer) pushTilemapModulate(m layerModulate) func() {
	if !m.active {
		return nil
	}
	l.savedTileLayers = l.savedTileLayers[:0]
	l.savedImageLayers = l.savedImageLayers[:0]
	l.savedObjectLayers = l.savedObjectLayers[:0]

	seenTM := make([]*tilemap.Tilemap, 0, 4)
	seenTL := make([]*tilemap.TileLayer, 0, 4)

	modulateTL := func(tl *tilemap.TileLayer) {
		for _, prev := range seenTL {
			if prev == tl {
				return
			}
		}
		seenTL = append(seenTL, tl)
		l.savedTileLayers = append(l.savedTileLayers, savedTileLayerTint{
			tl: tl, opacity: tl.Opacity, tint: tl.TintColor, tinted: tl.Tinted,
		})
		tl.Opacity *= m.alpha
		if m.tinted {
			if !tl.Tinted && tl.TintColor == 0 {
				tl.TintColor = m.tintRGB
			} else {
				tl.TintColor = multiplyColorRGBA(tl.TintColor, m.tintRGB)
			}
			tl.Tinted = true
		}
	}

	for _, it := range l.Items {
		if it.Tilemap == nil {
			continue
		}
		if it.TileLayer != nil {
			modulateTL(it.TileLayer)
			continue
		}
		dup := false
		for _, prev := range seenTM {
			if prev == it.Tilemap {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		seenTM = append(seenTM, it.Tilemap)
		for i := range it.Tilemap.Layers {
			modulateTL(&it.Tilemap.Layers[i])
		}
		for i := range it.Tilemap.ImageLayers {
			il := &it.Tilemap.ImageLayers[i]
			l.savedImageLayers = append(l.savedImageLayers, savedImageLayerTint{
				il: il, opacity: il.Opacity, tint: il.TintColor, tinted: il.Tinted,
			})
			il.Opacity *= m.alpha
			if m.tinted {
				if !il.Tinted && il.TintColor == 0 {
					il.TintColor = m.tintRGB
				} else {
					il.TintColor = multiplyColorRGBA(il.TintColor, m.tintRGB)
				}
				il.Tinted = true
			}
		}
		for i := range it.Tilemap.Objects {
			ol := &it.Tilemap.Objects[i]
			l.savedObjectLayers = append(l.savedObjectLayers, savedObjectLayerTint{
				ol: ol, opacity: ol.Opacity, tint: ol.TintColor, tinted: ol.Tinted,
			})
			ol.Opacity *= m.alpha
			if m.tinted {
				if !ol.Tinted && ol.TintColor == 0 {
					ol.TintColor = m.tintRGB
				} else {
					ol.TintColor = multiplyColorRGBA(ol.TintColor, m.tintRGB)
				}
				ol.Tinted = true
			}
		}
	}
	if len(l.savedTileLayers) == 0 && len(l.savedImageLayers) == 0 && len(l.savedObjectLayers) == 0 {
		return nil
	}
	return func() {
		for i := len(l.savedTileLayers) - 1; i >= 0; i-- {
			s := l.savedTileLayers[i]
			s.tl.Opacity = s.opacity
			s.tl.TintColor = s.tint
			s.tl.Tinted = s.tinted
		}
		for i := len(l.savedImageLayers) - 1; i >= 0; i-- {
			s := l.savedImageLayers[i]
			s.il.Opacity = s.opacity
			s.il.TintColor = s.tint
			s.il.Tinted = s.tinted
		}
		for i := len(l.savedObjectLayers) - 1; i >= 0; i-- {
			s := l.savedObjectLayers[i]
			s.ol.Opacity = s.opacity
			s.ol.TintColor = s.tint
			s.ol.Tinted = s.tinted
		}
		clear(l.savedTileLayers)
		clear(l.savedImageLayers)
		clear(l.savedObjectLayers)
		l.savedTileLayers = l.savedTileLayers[:0]
		l.savedImageLayers = l.savedImageLayers[:0]
		l.savedObjectLayers = l.savedObjectLayers[:0]
	}
}

func (l *Layer) drawBatchModulated(b *sprite.Batch, d *core.Drawing, stats *sprite.DrawCounter, m layerModulate) {
	if !m.active {
		drawBatchWithStats(b, d, stats)
		return
	}
	l.savedSprites = l.savedSprites[:0]
	for _, sp := range b.Sprites {
		if sp == nil {
			continue
		}
		origAlpha, origTint := m.applySprite(sp)
		l.savedSprites = append(l.savedSprites, savedSpriteTint{sp: sp, alpha: origAlpha, tint: origTint})
	}
	drawBatchWithStats(b, d, stats)
	for i := len(l.savedSprites) - 1; i >= 0; i-- {
		s := l.savedSprites[i]
		s.sp.Alpha = s.alpha
		s.sp.Tint = s.tint
	}
	clear(l.savedSprites)
	l.savedSprites = l.savedSprites[:0]
}

func drawDrawableModulated(d *core.Drawing, fn func(*core.Drawing), m layerModulate) {
	d.Save()
	if !m.active {
		fn(d)
		d.Restore()
		return
	}
	if m.alpha < 1 {
		d.SetAlpha(m.alpha)
	}
	startOp := len(d.Ops)
	fn(d)
	for i := startOp; i < len(d.Ops); i++ {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawAlpha:
			if m.alpha < 1 {
				op.X1 *= m.alpha
			}
		case core.DrawFillColor, core.DrawStrokeColor:
			if m.tinted {
				op.Color = multiplyColorRGBA(op.Color, m.tintRGB)
			}
		case core.DrawImage:
			if m.tinted {
				if op.Tinted() {
					op.Color = multiplyColorRGBA(op.Color, m.tintRGB)
				} else {
					tinted := d.AtlasSpriteImageOp(op, op.X1, op.Y1, op.X2, op.Y2, op.X, op.Y, op.W, op.H, true, m.tintRGB)
					tinted.Shader = op.Shader
					*op = tinted
				}
			}
		}
	}
	d.Restore()
}
