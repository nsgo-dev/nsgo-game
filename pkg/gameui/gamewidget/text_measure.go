package gamewidget

import (
	"math"
	"reflect"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

const maxTextMeasureCacheEntries = 2048

// BitmapFontMeasurer returns a TextMeasurer backed by font.Measure, scaling the
// bitmap font to each requested core.Font.Size when font.Size > 0.
func BitmapFontMeasurer(font *text.Font) TextMeasurer {
	return func(s string, f core.Font) (float32, float32) {
		if font == nil {
			return 0, 0
		}
		scale := float32(1)
		if font.Size > 0 && f.Size > 0 {
			scale = float32(f.Size) / font.Size
		}
		if s == "" {
			return 0, font.LineHeight * scale
		}
		sz := font.Measure(s, text.Options{Scale: scale, Wrap: text.WrapNone})
		return float32(sz.Width), float32(sz.Height)
	}
}

// SDFFontMeasurer returns a TextMeasurer backed by font.Measure at the requested core.Font.Size.
func SDFFontMeasurer(font *text.SDFFont) TextMeasurer {
	return func(s string, f core.Font) (float32, float32) {
		if font == nil {
			return 0, 0
		}
		size := float32(f.Size)
		if size <= 0 {
			size = font.Size
		}
		if s == "" {
			scale := float32(1)
			if font.Size > 0 && size > 0 {
				scale = size / font.Size
			}
			return 0, font.LineHeight * scale
		}
		sz := font.Measure(s, text.SDFOptions{Size: size, Wrap: text.WrapNone})
		return float32(sz.Width), float32(sz.Height)
	}
}

// DrawingTextMeasurer returns a TextMeasurer backed by d.MeasureText and d.TextMetrics.
func DrawingTextMeasurer(d *core.Drawing) TextMeasurer {
	return func(s string, f core.Font) (float32, float32) {
		if d == nil {
			return MeasureScreenText(s, float32(f.Size))
		}
		return measureSingleLineDrawing(d, s, f)
	}
}

func measureLineHeightDrawing(d *core.Drawing, f core.Font) float32 {
	if f.Size <= 0 {
		f.Size = core.DefaultFontSize
	}
	m := d.TextMetrics("Mg", f)
	if m.LineHeight > 0 {
		return m.LineHeight
	}
	if sum := m.Ascent + m.Descent; sum > 0 {
		return sum
	}
	return float32(f.Size) * 1.25
}

func measureSingleLineDrawing(d *core.Drawing, s string, f core.Font) (float32, float32) {
	if f.Size <= 0 {
		f.Size = core.DefaultFontSize
	}
	return d.MeasureText(s, f), measureLineHeightDrawing(d, f)
}

// textSpacing is extra space between characters in points at the measured font's size, and a multiple of the font's line height (<= 0 is 1).
type textSpacing struct {
	letter     float32
	lineHeight float32
}

// lineHeightScale returns the multiple the line height is scaled by.
func (sp textSpacing) lineHeightScale() float32 {
	if sp.lineHeight > 0 && !math.IsInf(float64(sp.lineHeight), 0) {
		return sp.lineHeight
	}
	return 1
}

// spacedLineWidth widens a single line's measured width w by letterSpacing as text.DrawPlatform lays it out: measured on d when there is one, otherwise by adding the spacing to each gap text.LetterSpacingGaps counts.
func spacedLineWidth(d *core.Drawing, line string, f core.Font, w, letterSpacing float32) float32 {
	if letterSpacing == 0 || math.IsNaN(float64(letterSpacing)) || math.IsInf(float64(letterSpacing), 0) {
		return w
	}
	if d != nil {
		return float32(text.MeasurePlatform(d, line, text.PlatformStyle{Font: f, LetterSpacing: letterSpacing}).Width)
	}
	return w + float32(letterSpacing*float32(text.LetterSpacingGaps(line)))
}

type textMeasureKey struct {
	text      string
	family    string
	size      core.Points
	weight    core.FontWeight
	italic    bool
	language  string
	maxWidth  uint32
	maxHeight uint32
	wrap      text.Wrap
	overrun   text.Overrun
	maxLines  int
	fitToBox  bool
	minScale  uint32
	letter    uint32
	lineScale uint32
}

type textBoxMeasurement struct {
	width      float32
	height     float32
	lineHeight float32
	lines      int
	truncated  bool
	overflow   bool
}

type measureSourceKind uint8

const (
	measureSourceFallback measureSourceKind = iota
	measureSourceDrawing
	measureSourceCustom
)

type textMeasureCache struct {
	kind       measureSourceKind
	customPtr  uintptr
	drawingSig float32
	entries    map[textMeasureKey]textBoxMeasurement
}

func (c *textMeasureCache) syncSource(kind measureSourceKind, customPtr uintptr, drawingSig float32) {
	if c.kind != kind || c.customPtr != customPtr || c.drawingSig != drawingSig {
		c.kind = kind
		c.customPtr = customPtr
		c.drawingSig = drawingSig
		clear(c.entries)
	}
}

func (c *textMeasureCache) get(k textMeasureKey) (textBoxMeasurement, bool) {
	if c == nil || c.entries == nil {
		return textBoxMeasurement{}, false
	}
	v, ok := c.entries[k]
	return v, ok
}

func (c *textMeasureCache) put(k textMeasureKey, v textBoxMeasurement) {
	if c == nil {
		return
	}
	if c.entries == nil {
		c.entries = make(map[textMeasureKey]textBoxMeasurement, 64)
	} else if len(c.entries) >= maxTextMeasureCacheEntries {
		clear(c.entries)
	}
	c.entries[k] = v
}

func funcPointer(fn TextMeasurer) uintptr {
	if fn == nil {
		return 0
	}
	return reflect.ValueOf(fn).Pointer()
}

// resolveWidgetWrap maps a widget's Wrap field to the effective pkg/text Wrap mode.
// On gameui widgets, WrapDefault preserves single-line behavior (WrapNone).
func resolveWidgetWrap(w text.Wrap) text.Wrap {
	if w == text.WrapDefault {
		return text.WrapNone
	}
	return w
}

// measureTextBox measures s with font inside maxWidth (when > 0) using wrap, overrun,
// and maxLines. Measurements use theme.TextMeasurer when set, otherwise theme.drawing
// (via core.Drawing.MeasureText/TextMetrics), and fall back to MeasureScreenText when
// laid out without a drawing. Results are cached on theme.measureCache per string,
// font, width, and layout options.
func measureTextBox(s string, font core.Font, maxWidth float32, wrap text.Wrap, overrun text.Overrun, maxLines int, theme *Theme) textBoxMeasurement {
	return measureTextBoxFit(s, font, maxWidth, 0, wrap, overrun, maxLines, false, 0, textSpacing{}, theme)
}

func measureTextBoxFit(s string, font core.Font, maxWidth, maxHeight float32, wrap text.Wrap, overrun text.Overrun, maxLines int, fitToBox bool, minScale float32, spacing textSpacing, theme *Theme) textBoxMeasurement {
	if font.Size <= 0 {
		font.Size = core.DefaultFontSize
	}
	effWrap := resolveWidgetWrap(wrap)
	if maxWidth < 0 || math.IsNaN(float64(maxWidth)) || math.IsInf(float64(maxWidth), 0) {
		maxWidth = 0
	}
	if maxHeight < 0 || math.IsNaN(float64(maxHeight)) || math.IsInf(float64(maxHeight), 0) {
		maxHeight = 0
	}
	if math.IsNaN(float64(minScale)) || math.IsInf(float64(minScale), 0) || minScale < 0 {
		minScale = 0
	}
	// Quantize positive dimensions to 0.25 pt so floating-point layout jitter hits the cache
	// without collapsing tiny positive dimensions into 0 (unlimited).
	quantDim := func(v float32) float32 {
		if v <= 0 {
			return 0
		}
		q := float32(math.Round(float64(v)*4) / 4)
		if q <= 0 {
			q = 0.25
		}
		return q
	}
	quantW := quantDim(maxWidth)
	quantH := quantDim(maxHeight)
	lineScale := spacing.lineHeightScale()

	var kind measureSourceKind
	var customPtr uintptr
	var drawingSig float32
	switch {
	case theme != nil && theme.TextMeasurer != nil:
		kind = measureSourceCustom
		customPtr = funcPointer(theme.TextMeasurer)
	case theme != nil && theme.drawing != nil:
		kind = measureSourceDrawing
		if theme.hasDrawingSig {
			drawingSig = theme.drawingSig
		} else {
			drawingSig = theme.drawing.MeasureText("iW", core.Font{Size: 16})
		}
	default:
		kind = measureSourceFallback
	}

	var cache *textMeasureCache
	if theme != nil {
		cache = theme.measureCache
	}
	key := textMeasureKey{
		text:      s,
		family:    font.Family,
		size:      font.Size,
		weight:    font.Weight,
		italic:    font.Italic,
		language:  font.Language,
		maxWidth:  math.Float32bits(quantW),
		maxHeight: math.Float32bits(quantH),
		wrap:      effWrap,
		overrun:   overrun,
		maxLines:  maxLines,
		fitToBox:  fitToBox,
		minScale:  math.Float32bits(minScale),
		letter:    math.Float32bits(spacing.letter),
		lineScale: math.Float32bits(lineScale),
	}
	if cache != nil {
		cache.syncSource(kind, customPtr, drawingSig)
		if hit, ok := cache.get(key); ok {
			return hit
		}
	}

	measureAt := func(f core.Font, ov text.Overrun) textBoxMeasurement {
		var r textBoxMeasurement
		// Letter spacing is given at font's size, so a FitToBox trial size scales it.
		letter := spacing.letter * float32(f.Size) / float32(font.Size)
		var spacingDrawing *core.Drawing
		if kind == measureSourceDrawing {
			spacingDrawing = theme.drawing
		}
		if effWrap == text.WrapNone && ov == text.OverrunNone && maxLines <= 0 && !strings.ContainsAny(s, "\n\r") {
			var w, h float32
			switch kind {
			case measureSourceCustom:
				w, h = theme.TextMeasurer(s, f)
				if h <= 0 {
					h = float32(f.Size) * 1.25
				}
			case measureSourceDrawing:
				w, h = measureSingleLineDrawing(theme.drawing, s, f)
			default:
				w, h = MeasureScreenText(s, float32(f.Size))
			}
			w = spacedLineWidth(spacingDrawing, s, f, w, letter)
			h *= lineScale
			r.width = w
			r.height = h
			r.lineHeight = h
			r.lines = 1
			if maxWidth > 0 && w > maxWidth {
				r.overflow = true
			}
			return r
		}
		var measureLine func(string) float32
		var lineH float32
		switch kind {
		case measureSourceCustom:
			m := theme.TextMeasurer
			measureLine = func(line string) float32 {
				w, h := m(line, f)
				if lineH <= 0 && h > 0 {
					lineH = h
				}
				return w
			}
			if s == "" {
				_, lineH = m("Mg", f)
			}
		case measureSourceDrawing:
			d := theme.drawing
			measureLine = func(line string) float32 {
				return d.MeasureText(line, f)
			}
			lineH = measureLineHeightDrawing(d, f)
		default:
			sz := float32(f.Size)
			measureLine = func(line string) float32 {
				w, _ := MeasureScreenText(line, sz)
				return w
			}
			_, lineH = MeasureScreenText("Mg", sz)
		}

		if s == "" {
			if lineH <= 0 {
				lineH = float32(f.Size) * 1.25
			}
			lineH *= lineScale
			r.height = lineH
			r.lineHeight = lineH
			r.lines = 1
			return r
		}
		if letter != 0 {
			measureUnspaced := measureLine
			measureLine = func(line string) float32 {
				return spacedLineWidth(spacingDrawing, line, f, measureUnspaced(line), letter)
			}
		}
		capLines := maxLines
		if maxHeight > 0 && ov != text.OverrunNone && lineH > 0 {
			hCap := max(1, int(math.Floor(float64((maxHeight+1e-4)/(lineH*lineScale)))))
			if capLines <= 0 || hCap < capLines {
				capLines = hCap
			}
		}
		laid := text.LayoutLines(s, text.LineLayoutOptions{
			MaxWidth: maxWidth,
			Wrap:     effWrap,
			Overrun:  ov,
			MaxLines: capLines,
			Ellipsis: "…",
		}, measureLine)
		if lineH <= 0 {
			if kind == measureSourceCustom {
				_, lineH = theme.TextMeasurer("Mg", f)
			}
			if lineH <= 0 {
				lineH = float32(f.Size) * 1.25
			}
		}
		lineH *= lineScale
		nLines := len(laid.Lines)
		if nLines == 0 {
			nLines = 1
		}
		r.width = laid.MaxLineWidth
		r.height = float32(nLines) * lineH
		r.lineHeight = lineH
		r.lines = nLines
		r.truncated = laid.Truncated
		r.overflow = laid.Overflow
		return r
	}

	effFont := font
	if fitToBox && (maxWidth > 0 || maxHeight > 0) && s != "" {
		lo := minScale
		if lo <= 0 {
			lo = 0.1
		}
		if lo > 1 {
			lo = 1
		}
		hi := float32(1)
		fits := func(scale float32) bool {
			f := font
			f.Size = core.Points(float32(font.Size) * scale)
			if f.Size <= 0 {
				f.Size = 0.5
			}
			m := measureAt(f, text.OverrunNone)
			if m.overflow {
				return false
			}
			if maxWidth > 0 && m.width > maxWidth+1e-3 {
				return false
			}
			if maxHeight > 0 && m.height > maxHeight+1e-3 {
				return false
			}
			return true
		}
		bestScale := hi
		if !fits(hi) {
			if lo >= hi || !fits(lo) {
				bestScale = lo
			} else {
				for range 20 {
					mid := lo + float32((hi-lo)*0.5)
					if fits(mid) {
						lo = mid
					} else {
						hi = mid
					}
				}
				bestScale = lo
			}
		}
		effFont.Size = core.Points(float32(font.Size) * bestScale)
		if effFont.Size <= 0 {
			effFont.Size = 0.5
		}
	}

	res := measureAt(effFont, overrun)

	if cache != nil {
		cache.put(key, res)
	}
	return res
}
