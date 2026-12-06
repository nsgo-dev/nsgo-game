package text

import "github.com/nsgo-dev/nsgo/core"

// PlatformStyle configures platform-rendered text drawn with DrawPlatform.
//
// Its zero value draws in core.DefaultFontSize at full opacity, left-aligned,
// on the alphabetic baseline, keeping the drawing's current fill color, with no
// wrapping.
type PlatformStyle struct {
	// Effects configures outline, drop shadow (including blur), underline, and strikethrough.
	Effects TextEffects
	// Font selects the platform font family, size, weight, italic, and language.
	// When Font.Size <= 0, core.DefaultFontSize is used.
	Font core.Font
	// Color sets the text fill color when non-zero; when 0, the drawing's
	// current fill color is kept.
	Color core.Color
	// Alpha sets the text opacity from 0 to 1; 0 means 1 (keep full opacity).
	// A negative value draws nothing.
	Alpha float32
	// Align aligns each line horizontally (AlignLeft, AlignCenter, AlignRight, AlignStart, or AlignEnd).
	Align Align
	// Baseline sets which line of text sits at y (zero value is core.BaselineAlphabetic).
	Baseline core.TextBaseline
	// MaxWidth wraps lines to fit within MaxWidth points when > 0, and defines the alignment box [x, x+MaxWidth] for centered, right, start, and end alignment. When MaxWidth <= 0, lines do not wrap and non-left alignments align relative to x directly.
	MaxWidth float32
	// Wrap selects how lines break when MaxWidth > 0 (WrapDefault uses WrapWordSmart).
	Wrap Wrap
	// LineBreak controls CJK prohibited-character (kinsoku) strictness (LineBreakStrict or LineBreakNormal).
	LineBreak LineBreakStyle
	// Overrun controls how text exceeding MaxWidth or MaxLines is clipped or ellipsized.
	Overrun Overrun
	// MaxLines caps the number of laid-out lines when > 0.
	MaxLines int
	// Direction optionally declares the base text direction for bidi ordering and AlignStart/AlignEnd (DirectionAuto detects each paragraph's base direction from its first strong character).
	Direction RichDirection
	// LineHeight overrides the distance between consecutive lines in points when > 0.
	// When <= 0, it uses the font's measured line height from d.TextMetrics.
	LineHeight float32
	// LineSpacing adds extra vertical space between lines, in points.
	LineSpacing float32
}

// DrawPlatform draws text at (x, y) into d using core.Drawing.FillText.
//
// It draws inside the drawing's active transform stack so text scales
// automatically with a game view's virtual resolution transform, and wraps its
// style changes in Save/Restore so fill color, alpha, alignment, and baseline
// never leak to subsequent draw calls.
func DrawPlatform(d *core.Drawing, text string, x, y float32, style PlatformStyle) {
	if d == nil || text == "" || style.Alpha < 0 {
		return
	}
	font := resolvePlatformFont(style.Font)
	alpha := resolveAlpha(style.Alpha)
	res := LayoutLines(text, style.lineLayoutOptions(), func(line string) float32 {
		return d.MeasureText(line, font)
	})
	lines := res.Lines
	if len(lines) == 0 {
		return
	}

	var lineStep float32
	if len(lines) > 1 {
		lineStep = resolvePlatformLineHeight(d, font, style.LineHeight) + style.LineSpacing
	}

	maxW := style.MaxWidth
	if !finite32(maxW) || maxW < 0 {
		maxW = 0
	}

	lineAlign := func(i int) Align {
		return resolveAlign(style.Align, resolveBaseDirection(style.Direction, res.lineDir(i)))
	}
	lineTextAlign := func(a Align) (core.TextAlign, float32) {
		switch a {
		case AlignCenter:
			if maxW > 0 {
				return core.TextAlignCenter, x + maxW/2
			}
			return core.TextAlignCenter, x
		case AlignRight:
			if maxW > 0 {
				return core.TextAlignRight, x + maxW
			}
			return core.TextAlignRight, x
		default:
			return core.TextAlignLeft, x
		}
	}

	fx := style.Effects
	hasOutline := fx.hasOutline()
	hasShadow := fx.hasShadow()
	hasLines := fx.Underline || fx.Strike

	var metrics core.TextMetrics
	var baseOffset float32
	if hasLines {
		metrics = d.TextMetrics("Mg", font)
		baseOffset = platformBaselineOffset(style.Baseline, metrics)
	}

	lineLeftFor := func(a Align, drawX, lineW float32) float32 {
		switch a {
		case AlignCenter:
			return drawX - lineW/2
		case AlignRight:
			return drawX - lineW
		default:
			return drawX
		}
	}

	drawDecorations := func(pad float32, overrideColor core.Color) {
		if !hasLines {
			return
		}
		if overrideColor != 0 {
			d.Save()
			d.SetFillColor(overrideColor)
		}
		for i, line := range lines {
			if line == "" {
				continue
			}
			lineW := d.MeasureText(line, font)
			if lineW <= 0 {
				continue
			}
			a := lineAlign(i)
			_, drawX := lineTextAlign(a)
			lx := lineLeftFor(a, drawX, lineW)
			lineBaseY := y + float32(i)*lineStep + baseOffset
			dm := platformDecorationMetrics(lineBaseY, metrics.Ascent, metrics.Descent, float32(font.Size))
			if fx.Underline {
				d.FillRect(lx-pad, dm.underlineY-pad, lineW+2*pad, dm.thickness+2*pad)
			}
			if fx.Strike {
				d.FillRect(lx-pad, dm.strikeY-pad, lineW+2*pad, dm.thickness+2*pad)
			}
		}
		if overrideColor != 0 {
			d.Restore()
		}
	}

	d.Save()
	if style.Color != 0 {
		d.SetFillColor(style.Color)
	}
	if alpha < 1 {
		d.SetAlpha(alpha)
	}
	curTA, _ := lineTextAlign(lineAlign(0))
	d.SetTextAlign(curTA)
	d.SetTextBaseline(style.Baseline)

	if hasShadow {
		blur := fx.ShadowBlur
		if !finite32(blur) || blur < 0 {
			blur = 0
		}
		d.SetShadow(fx.ShadowColor, float32(fx.Shadow.X), float32(fx.Shadow.Y), blur)
	}

	if hasOutline {
		d.SetStrokeColor(fx.OutlineColor).
			SetLineWidth(fx.Outline * 2).
			SetLineJoin(core.JoinRound)
		for i, line := range lines {
			if line == "" {
				continue
			}
			ta, drawX := lineTextAlign(lineAlign(i))
			if ta != curTA {
				d.SetTextAlign(ta)
				curTA = ta
			}
			d.StrokeText(line, drawX, y+float32(i)*lineStep, font)
		}
		if hasLines {
			drawDecorations(fx.Outline, fx.OutlineColor)
		}
		if hasShadow {
			// Clear shadow before filling so the fill does not double-shadow over the outline.
			d.SetShadow(core.Transparent, 0, 0, 0)
		}
	}

	for i, line := range lines {
		if line == "" {
			continue
		}
		ta, drawX := lineTextAlign(lineAlign(i))
		if ta != curTA {
			d.SetTextAlign(ta)
			curTA = ta
		}
		d.FillText(line, drawX, y+float32(i)*lineStep, font)
	}
	if hasLines {
		drawDecorations(0, 0)
	}
	d.Restore()
}

// MeasurePlatform returns the bounding width and height of text laid out with
// style on d.
func MeasurePlatform(d *core.Drawing, text string, style PlatformStyle) core.Size {
	if d == nil || text == "" {
		return core.Size{}
	}
	font := resolvePlatformFont(style.Font)
	res := LayoutLines(text, style.lineLayoutOptions(), func(line string) float32 {
		return d.MeasureText(line, font)
	})
	lines := res.Lines
	if len(lines) == 0 {
		return core.Size{}
	}
	var maxW float32
	for _, line := range lines {
		if w := d.MeasureText(line, font); w > maxW {
			maxW = w
		}
	}
	lineHeight := resolvePlatformLineHeight(d, font, style.LineHeight)
	height := float32(len(lines))*lineHeight + float32(len(lines)-1)*style.LineSpacing
	return core.Size{Width: core.Points(maxW), Height: core.Points(height)}
}

func (style PlatformStyle) lineLayoutOptions() LineLayoutOptions {
	return LineLayoutOptions{
		MaxWidth:  style.MaxWidth,
		Wrap:      style.Wrap,
		LineBreak: style.LineBreak,
		Overrun:   style.Overrun,
		MaxLines:  style.MaxLines,
		Ellipsis:  "…",
	}
}

func resolvePlatformFont(font core.Font) core.Font {
	if font.Size <= 0 {
		font.Size = core.DefaultFontSize
	}
	return font
}

func resolvePlatformLineHeight(d *core.Drawing, font core.Font, override float32) float32 {
	if override > 0 {
		return override
	}
	m := d.TextMetrics("Mg", font)
	if m.LineHeight > 0 {
		return m.LineHeight
	}
	if sum := m.Ascent + m.Descent; sum > 0 {
		return sum
	}
	return float32(font.Size) * 1.2
}
