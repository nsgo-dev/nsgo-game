package sprite

import (
	"image"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/shaderref"
	"github.com/nsgo-dev/nsgo/core"
)

// The paints Batch.Draw shades sprites with carry CPU references (shaderref), so softraster.RenderOps, and with it gametest's goldens, draws them as the CPU fallback (-tags nsgo_noshader) does instead of unshaded.

// premulRGBA returns a premultiplied copy of img with img's bounds.
func premulRGBA(img image.Image) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(b)
	if src, ok := img.(*image.RGBA); ok {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			copy(out.Pix[out.PixOffset(b.Min.X, y):out.PixOffset(b.Max.X, y)], src.Pix[src.PixOffset(b.Min.X, y):])
		}
		return out
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(r>>8), uint8(g>>8), uint8(bl>>8), uint8(a>>8)
		}
	}
	return out
}

// registerColorMatrixReference records how paint, made from m by ColorMatrixProgram, draws on the CPU: every texel through m, as drawEffectCPU's ColorMatrix stage draws it.
func registerColorMatrixReference(paint core.ShaderPaint, m ColorMatrix) {
	if !shaderref.Enabled() {
		return
	}
	shaderref.Register(paint, func(src image.Image) *image.RGBA {
		out := premulRGBA(src)
		applyColorMatrixRGBA(out, m)
		return out
	})
}

// registerEffectReference records how paint, made by drawEffectGPU for s, draws on the CPU: the padded frame as drawEffectCPU renders it, at the atlas pixels the frame and its outline padding cover, and transparent elsewhere.
func (s *Sprite) registerEffectReference(paint core.ShaderPaint, atlasImage core.ImageSource, reduceFlashes bool, cm *ColorMatrix) {
	if !shaderref.Enabled() || s.Effect == nil {
		return
	}
	fx := *s.Effect
	fx.PaletteSwap.Entries = slices.Clone(fx.PaletteSwap.Entries)
	f := s.Frame
	var tint core.Color
	if s.tinted() {
		tint = s.Tint
	}
	var matrix *ColorMatrix
	if cm != nil {
		m := *cm
		matrix = &m
	}
	shaderref.Register(paint, func(src image.Image) *image.RGBA {
		b := src.Bounds()
		rgba := imageToPremulRGBA(src)
		if rgba == nil {
			return image.NewRGBA(b)
		}
		pxPerPtX, pxPerPtY := atlasPixelScale(atlasImage, rgba)
		sx0 := int(math.Round(float64(f.X) * pxPerPtX))
		sy0 := int(math.Round(float64(f.Y) * pxPerPtY))
		srcW := int(math.Round(float64(f.W) * pxPerPtX))
		srcH := int(math.Round(float64(f.H) * pxPerPtY))
		if srcW <= 0 || srcH <= 0 {
			return image.NewRGBA(b)
		}
		pad := fx.Outline.padding()
		out := image.NewRGBA(image.Rect(0, 0, srcW+2*pad, srcH+2*pad))
		var scratch effectScratch
		applyEffectInto(out, &scratch, rgba, sx0, sy0, srcW, srcH, pad, tint, &fx, reduceFlashes, matrix)
		// applyEffectInto reads rgba from its own origin, which is src's.
		out.Rect = out.Rect.Add(b.Min.Add(image.Pt(sx0-pad, sy0-pad)))
		return out
	})
}
