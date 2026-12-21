package gamewidget

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

func rectPath(x, y, w, h, r float32) *core.Path {
	p := new(core.Path)
	if w <= 0 || h <= 0 {
		return p
	}
	if r > 0 {
		maxR := min(w, h) / 2
		if r > maxR {
			r = maxR
		}
		return p.RoundRect(x, y, w, h, r)
	}
	return p.Rect(x, y, w, h)
}

func resolveRadius(override, base float32) float32 {
	if override < 0 {
		return 0
	}
	if override > 0 {
		return override
	}
	return max(0, base)
}

func drawCustomBackground(d *core.Drawing, fn func(*core.Drawing, core.Bounds), b core.Bounds) {
	d.Save()
	fn(d, b)
	d.Restore()
}

func drawCustomFrame(d *core.Drawing, b core.Bounds, state WidgetState, drawBg func(*core.Drawing, core.Bounds), frame FrameDrawer, ns *NineSlice, themeFrame, fallbackFrame FrameDrawer) bool {
	if drawBg != nil {
		drawCustomBackground(d, drawBg, b)
		return true
	}
	if frame != nil {
		d.Save()
		frame(d, b, state)
		d.Restore()
		return true
	}
	if ns != nil {
		d.Save()
		ns.Draw(d, b)
		d.Restore()
		return true
	}
	if themeFrame != nil {
		d.Save()
		themeFrame(d, b, state)
		d.Restore()
		return true
	}
	if fallbackFrame != nil {
		d.Save()
		fallbackFrame(d, b, state)
		d.Restore()
		return true
	}
	return false
}

func drawText(d *core.Drawing, widgetDrawer TextDrawer, theme *Theme, params TextDrawParams) {
	if widgetDrawer != nil {
		d.Save()
		widgetDrawer(d, params)
		d.Restore()
		return
	}
	if theme != nil && theme.TextDrawer != nil {
		d.Save()
		theme.TextDrawer(d, params)
		d.Restore()
		return
	}
	hasLayoutOpts := params.Wrap != text.WrapDefault || params.Overrun != text.OverrunNone || params.MaxLines > 0 || params.FitToBox || params.MaxHeight > 0 || params.LetterSpacing != 0 || params.LineHeightScale > 0
	if !params.Effects.IsZero() || hasLayoutOpts {
		align := text.AlignLeft
		switch params.Align {
		case core.TextAlignCenter:
			align = text.AlignCenter
		case core.TextAlignEnd, core.TextAlignRight:
			align = text.AlignRight
		}
		style := text.PlatformStyle{
			Effects:  params.Effects,
			Font:     params.Font,
			Color:    params.Color,
			Align:    align,
			Baseline: params.Baseline,
		}
		drawX, drawY := params.X, params.Y
		if hasLayoutOpts {
			style.Wrap = resolveWidgetWrap(params.Wrap)
			style.Overrun = params.Overrun
			style.MaxLines = params.MaxLines
			style.MaxHeight = params.MaxHeight
			style.FitToBox = params.FitToBox
			style.MinScale = params.MinScale
			style.LetterSpacing = params.LetterSpacing
			style.LineHeightScale = params.LineHeightScale
			if params.MaxWidth > 0 {
				style.MaxWidth = params.MaxWidth
				switch align {
				case text.AlignCenter:
					drawX = params.X - float32(params.MaxWidth/2)
				case text.AlignRight:
					drawX = params.X - params.MaxWidth
				}
			}
			if params.Baseline == core.BaselineMiddle {
				style.Baseline = core.BaselineTop
				sz := text.MeasurePlatform(d, params.Text, style)
				drawY = params.Y - float32(float32(sz.Height)/2)
			}
		}
		text.DrawPlatform(d, params.Text, drawX, drawY, style)
		return
	}
	d.SetFillColor(params.Color).
		SetTextAlign(params.Align).
		SetTextBaseline(params.Baseline).
		FillText(params.Text, params.X, params.Y, params.Font)
}

func drawFocusRing(d *core.Drawing, b core.Bounds, radius float32, theme *Theme) {
	var style *FocusRingStyle
	if theme != nil {
		style = theme.FocusRing
	}
	DrawFocusRing(d, b, radius, style, theme)
}

func (p *Panel) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := p.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	if drawCustomFrame(d, b, state, p.DrawBackground, p.FrameDrawer, nil, nil, nil) {
		return
	}
	radius := resolveRadius(p.CornerRadius, theme.CornerRadius)
	backdropActive := p.Backdrop.Active()
	if backdropActive {
		drawBackdropSurface(d, theme, b, UniformCorners(radius), p.Backdrop, 1)
	}
	bg := p.Background
	if bg == 0 && !backdropActive {
		bg = theme.PanelBackground
	}
	if p.Material != nil && p.Material.shadersEnabled(theme) {
		if p.NineSlice != nil && p.Material.Mode != UIMaterialFill {
			if p.Material.drawShaded(d, b, state, 0, false, UniformCorners(radius), bg, theme, func(d *core.Drawing) {
				p.NineSlice.Draw(d, b)
			}) {
				return
			}
		} else if p.Material.Mode != UIMaterialShade {
			if p.Material.drawFill(d, b, state, 0, false, UniformCorners(radius), bg, theme) {
				if state.DropHover && !state.Disabled {
					borderW := max(theme.BorderWidth, max(2, theme.FocusWidth))
					if visibleColor(theme.Accent) && borderW > 0 {
						x, y := float32(b.Origin.X), float32(b.Origin.Y)
						d.SetStrokeColor(theme.Accent).SetLineWidth(borderW).StrokePath(rectPath(x, y, w, h, radius))
					}
				}
				return
			}
		}
	}
	if p.NineSlice != nil {
		d.Save()
		p.NineSlice.Draw(d, b)
		d.Restore()
		return
	}
	var box *StyleBox
	if p.Background == 0 && p.Border == 0 && !backdropActive {
		box = theme.widgetStyle(StyleTypePanel, p.Variation, state).box
	}
	if drawStyledFrame(d, b, state, theme, box, theme.PanelFrame, theme.FrameDrawer) {
		return
	}
	x, y := float32(b.Origin.X), float32(b.Origin.Y)
	shape := rectPath(x, y, w, h, radius)

	if p.Background == 0 && p.Material != nil && visibleColor(p.Material.FallbackColor) {
		bg = p.Material.FallbackColor
	}
	if bg != 0 && bg != core.Transparent {
		d.SetFillColor(bg).FillPath(shape, core.NonZero)
	}

	border := p.Border
	if border == 0 {
		border = theme.PanelBorder
	}
	borderW := theme.BorderWidth
	if state.DropHover && !state.Disabled {
		border = theme.Accent
		borderW = max(borderW, max(2, theme.FocusWidth))
	}
	if border != 0 && border != core.Transparent && borderW > 0 {
		d.SetStrokeColor(border).SetLineWidth(borderW).StrokePath(shape)
	}
}

func (b *VBox) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	if b.bounds.Size.Width <= 0 || b.bounds.Size.Height <= 0 {
		return
	}
	if drawCustomFrame(d, b.bounds, state, b.DrawBackground, b.FrameDrawer, nil, nil, nil) {
		return
	}
	r := UniformCorners(max(0, b.screenCornerRadius))
	if b.Backdrop.Active() {
		drawBackdropSurface(d, theme, b.bounds, r, b.Backdrop, 1)
	}
	bg := b.screenBG
	if b.Material != nil && b.Material.shadersEnabled(theme) {
		if b.NineSlice != nil && b.Material.Mode != UIMaterialFill {
			if b.Material.drawShaded(d, b.bounds, state, 0, false, r, bg, theme, func(d *core.Drawing) {
				b.NineSlice.Draw(d, b.bounds)
			}) {
				return
			}
		} else if b.Material.Mode != UIMaterialShade {
			if b.Material.drawFill(d, b.bounds, state, 0, false, r, bg, theme) {
				return
			}
		}
	}
	if b.NineSlice != nil {
		d.Save()
		b.NineSlice.Draw(d, b.bounds)
		d.Restore()
		return
	}
	if !visibleColor(bg) && b.Material != nil {
		bg = b.Material.FallbackColor
	}
	if visibleColor(bg) {
		clipR := r
		if b.Material != nil {
			clipR = b.Material.effectiveClipRadius(r)
		}
		x, y := float32(b.bounds.Origin.X), float32(b.bounds.Origin.Y)
		w, h := float32(b.bounds.Size.Width), float32(b.bounds.Size.Height)
		d.SetFillColor(bg).FillPath(boxPath(new(core.Path), x, y, w, h, clipR), core.NonZero)
		return
	}
	if !b.Backdrop.Active() && b.Variation != "" && theme != nil {
		if box := theme.widgetStyle(StyleTypePanel, b.Variation, state).box; box != nil {
			box.drawWithState(d, b.bounds, state, theme)
		}
	}
}

func (b *HBox) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	if b.bounds.Size.Width <= 0 || b.bounds.Size.Height <= 0 {
		return
	}
	if drawCustomFrame(d, b.bounds, state, b.DrawBackground, b.FrameDrawer, nil, nil, nil) {
		return
	}
	r := UniformCorners(max(0, b.screenCornerRadius))
	if b.Backdrop.Active() {
		drawBackdropSurface(d, theme, b.bounds, r, b.Backdrop, 1)
	}
	bg := b.screenBG
	if b.Material != nil && b.Material.shadersEnabled(theme) {
		if b.NineSlice != nil && b.Material.Mode != UIMaterialFill {
			if b.Material.drawShaded(d, b.bounds, state, 0, false, r, bg, theme, func(d *core.Drawing) {
				b.NineSlice.Draw(d, b.bounds)
			}) {
				return
			}
		} else if b.Material.Mode != UIMaterialShade {
			if b.Material.drawFill(d, b.bounds, state, 0, false, r, bg, theme) {
				return
			}
		}
	}
	if b.NineSlice != nil {
		d.Save()
		b.NineSlice.Draw(d, b.bounds)
		d.Restore()
		return
	}
	if !visibleColor(bg) && b.Material != nil {
		bg = b.Material.FallbackColor
	}
	if visibleColor(bg) {
		clipR := r
		if b.Material != nil {
			clipR = b.Material.effectiveClipRadius(r)
		}
		x, y := float32(b.bounds.Origin.X), float32(b.bounds.Origin.Y)
		w, h := float32(b.bounds.Size.Width), float32(b.bounds.Size.Height)
		d.SetFillColor(bg).FillPath(boxPath(new(core.Path), x, y, w, h, clipR), core.NonZero)
		return
	}
	if !b.Backdrop.Active() && b.Variation != "" && theme != nil {
		if box := theme.widgetStyle(StyleTypePanel, b.Variation, state).box; box != nil {
			box.drawWithState(d, b.bounds, state, theme)
		}
	}
}

func (l *Label) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := l.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	style := theme.widgetStyle(StyleTypeLabel, l.Variation, state)
	if !drawCustomFrame(d, b, state, l.DrawBackground, l.FrameDrawer, l.NineSlice, nil, nil) {
		if l.Background != 0 && l.Background != core.Transparent {
			x, y := float32(b.Origin.X), float32(b.Origin.Y)
			r := max(0, l.CornerRadius)
			d.SetFillColor(l.Background).FillPath(rectPath(x, y, w, h, r), core.NonZero)
		} else if l.Background == 0 && style.box != nil {
			style.box.drawWithState(d, b, state, theme)
		}
	}
	if l.Text == "" {
		return
	}
	x := float32(b.Origin.X) + float32(l.Padding.Left) + float32(style.offset.X)
	y := float32(b.Origin.Y) + float32(l.Padding.Top) + float32(style.offset.Y)
	innerW := max(0, w-float32(l.Padding.Left+l.Padding.Right))
	innerH := max(0, h-float32(l.Padding.Top+l.Padding.Bottom))
	font := resolveFont(l.Font, theme.styleFont(StyleTypeLabel, l.Variation), theme.TextScale)
	sp := l.textSpacing(theme)
	col := l.Color
	if col == 0 {
		col = style.textColor
	}
	if col == 0 {
		col = theme.Text
	}
	align := l.TextAlign
	if align == 0 {
		align = core.TextAlignStart
	}
	tx := x
	switch align {
	case core.TextAlignCenter:
		tx = x + float32(innerW/2)
	case core.TextAlignEnd, core.TextAlignRight:
		tx = x + innerW
	}
	maxH := l.MaxHeight
	if l.FitToBox && innerH > 0 {
		if maxH <= 0 || innerH < maxH {
			maxH = innerH
		}
	}
	drawText(d, l.TextDrawer, theme, TextDrawParams{
		Text:      l.Text,
		X:         tx,
		Y:         y + float32(innerH/2),
		Font:      font,
		Color:     col,
		Effects:   resolveTextEffects(l.Effects, theme.TextEffects),
		Align:     align,
		Baseline:  core.BaselineMiddle,
		MaxWidth:  innerW,
		MaxHeight: maxH,
		FitToBox:  l.FitToBox,
		MinScale:  l.MinScale,
		Wrap:      l.Wrap,
		Overrun:   l.Overrun,
		MaxLines:  l.MaxLines,
		Bounds:    b,

		LetterSpacing:   sp.letter,
		LineHeightScale: sp.lineHeight,
	})
}

func (b *Button) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := b.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(b.CornerRadius, theme.CornerRadius)

	style := theme.widgetStyle(StyleTypeButton, b.Variation, state)
	fill := theme.Background
	if b.Background != 0 {
		fill = b.Background
	}
	border := theme.Border
	textColor := theme.Text
	if state.Disabled {
		textColor = theme.DisabledText
	}
	if style.textColor != 0 {
		textColor = style.textColor
	}
	if b.TextColor != 0 && !state.Disabled {
		textColor = b.TextColor
	}
	switch {
	case state.Disabled:
		fill = theme.Disabled
	case state.DropHover:
		fill = theme.Hover
		border = theme.Accent
	case state.Pressed:
		fill = theme.Active
		border = theme.Accent
	case state.Hovered:
		fill = theme.Hover
	}

	if b.Backdrop.Active() {
		drawBackdropSurface(d, theme, rect, UniformCorners(radius), b.Backdrop, 1)
	}
	frameDrawn := drawCustomFrame(d, rect, state, b.DrawBackground, b.FrameDrawer, nil, nil, nil)
	if !frameDrawn && b.Material != nil && b.Material.shadersEnabled(theme) {
		if b.NineSlice != nil && b.Material.Mode != UIMaterialFill {
			frameDrawn = b.Material.drawShaded(d, rect, state, 0, false, UniformCorners(radius), fill, theme, func(d *core.Drawing) {
				b.NineSlice.Draw(d, rect)
			})
		} else if b.Material.Mode != UIMaterialShade {
			frameDrawn = b.Material.drawFill(d, rect, state, 0, false, UniformCorners(radius), fill, theme)
		}
	}
	if !frameDrawn && b.NineSlice != nil {
		d.Save()
		b.NineSlice.Draw(d, rect)
		d.Restore()
		frameDrawn = true
	}
	if !frameDrawn {
		var box *StyleBox
		if b.Background == 0 && !b.Backdrop.Active() {
			box = style.box
		}
		if !drawStyledFrame(d, rect, state, theme, box, theme.ButtonFrame, theme.FrameDrawer) {
			if b.Background == 0 && !state.Disabled && !state.Pressed && !state.Hovered && b.Material != nil && visibleColor(b.Material.FallbackColor) {
				fill = b.Material.FallbackColor
			}
			shape := rectPath(x, y, w, h, radius)
			if !(b.Backdrop.Active() && b.Background == 0 && !state.Disabled && !state.Pressed && !state.Hovered && !state.DropHover) {
				d.SetFillColor(fill).FillPath(shape, core.NonZero)
			}
			if border != 0 && border != core.Transparent && theme.BorderWidth > 0 {
				d.SetStrokeColor(border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
			}
		}
	}

	if state.Focused && !state.Disabled {
		if style.focusBox != nil {
			style.focusBox.drawWithState(d, rect, state, theme)
		} else {
			drawFocusRing(d, rect, radius, theme)
		}
	}

	if b.Text != "" {
		x += float32(style.offset.X)
		y += float32(style.offset.Y)
		font := resolveFont(b.Font, theme.styleFont(StyleTypeButton, b.Variation), theme.TextScale)
		var padL, padR, padT, padB float32
		if b.Padding != (core.Edges{}) {
			padL = float32(b.Padding.Left)
			padR = float32(b.Padding.Right)
			padT = float32(b.Padding.Top)
			padB = float32(b.Padding.Bottom)
		} else {
			pad := max(theme.Padding, 4)
			padL, padR = pad, pad
			padT, padB = pad*0.5, pad*0.5
		}
		innerW := max(0, w-padL-padR)
		innerH := max(0, h-padT-padB)
		centerX := x + padL + float32(innerW/2)
		if b.Padding == (core.Edges{}) {
			centerX = x + float32(w/2)
		}
		maxH := b.MaxHeight
		if b.FitToBox && innerH > 0 {
			if maxH <= 0 || innerH < maxH {
				maxH = innerH
			}
		}
		drawText(d, b.TextDrawer, theme, TextDrawParams{
			Text:      b.Text,
			X:         centerX,
			Y:         y + float32(h/2),
			Font:      font,
			Color:     textColor,
			Effects:   resolveTextEffects(b.Effects, theme.TextEffects),
			Align:     core.TextAlignCenter,
			Baseline:  core.BaselineMiddle,
			MaxWidth:  innerW,
			MaxHeight: maxH,
			FitToBox:  b.FitToBox,
			MinScale:  b.MinScale,
			Wrap:      b.Wrap,
			Overrun:   b.Overrun,
			MaxLines:  b.MaxLines,
			Bounds:    rect,
		})
	}
}

func (t *Toggle) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := t.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(0, theme.CornerRadius)
	style := theme.widgetStyle(StyleTypeToggle, t.Variation, state)

	if !drawCustomFrame(d, rect, state, t.DrawBackground, t.FrameDrawer, t.NineSlice, nil, nil) {
		if t.Background == 0 && style.box != nil {
			style.box.drawWithState(d, rect, state, theme)
		} else if !state.Disabled && state.Pressed {
			d.SetFillColor(theme.Active).FillPath(rectPath(x, y, w, h, radius), core.NonZero)
		} else if !state.Disabled && state.Hovered {
			d.SetFillColor(theme.Hover).FillPath(rectPath(x, y, w, h, radius), core.NonZero)
		} else if t.Background != 0 && t.Background != core.Transparent {
			d.SetFillColor(t.Background).FillPath(rectPath(x, y, w, h, radius), core.NonZero)
		}
	}

	if state.Focused && !state.Disabled {
		if style.focusBox != nil {
			style.focusBox.drawWithState(d, rect, state, theme)
		} else {
			drawFocusRing(d, rect, radius, theme)
		}
	}

	font := resolveFont(t.Font, theme.styleFont(StyleTypeToggle, t.Variation), theme.TextScale)
	pad := min(max(theme.Padding*0.5, 4), w*0.25)
	boxSize := min(max(float32(font.Size)*1.15, 16), max(h-4, 8))
	cy := y + float32(h/2)

	accent := theme.Accent
	textColor := theme.Text
	if state.Disabled {
		textColor = theme.DisabledText
	}
	if style.textColor != 0 {
		textColor = style.textColor
	}
	if t.TextColor != 0 && !state.Disabled {
		textColor = t.TextColor
	}
	trackColor := theme.Track
	if state.Disabled {
		accent = theme.Disabled
		trackColor = theme.Disabled
	} else if state.Pressed {
		accent = theme.AccentActive
	} else if state.Hovered {
		accent = theme.AccentHover
	}

	trackBox := theme.partBox(StyleTypeToggle, t.Variation, StylePartTrack, state)
	var checkBox *StyleBox
	if t.Checked {
		checkBox = theme.partBox(StyleTypeToggle, t.Variation, StylePartCheck, state)
	}
	var indicatorRight float32
	if t.Style == ToggleSwitch {
		tw := min(boxSize*1.8, max(w-2*pad, boxSize))
		th := boxSize
		tx := x + pad
		ty := cy - float32(th/2)
		if !drawPart(d, trackBox, tx, ty, tw, th, state, theme) {
			pill := rectPath(tx, ty, tw, th, th/2)
			fill := trackColor
			if t.Checked {
				fill = accent
			}
			d.SetFillColor(fill).FillPath(pill, core.NonZero)
			if theme.BorderWidth > 0 {
				d.SetStrokeColor(theme.Border).SetLineWidth(theme.BorderWidth).StrokePath(pill)
			}
		}
		drawPart(d, checkBox, tx, ty, tw, th, state, theme)
		knobR := max(float32(th/2)-2.5, 2)
		knobX := tx + float32(th/2)
		if t.Checked {
			knobX = tx + tw - float32(th/2)
		}
		if !drawPart(d, theme.partBox(StyleTypeToggle, t.Variation, StylePartKnob, state), knobX-knobR, cy-knobR, 2*knobR, 2*knobR, state, theme) {
			knob := new(core.Path).Arc(knobX, cy, knobR, 0, 2*math.Pi, false)
			d.SetFillColor(textColor).FillPath(knob, core.NonZero)
		}
		indicatorRight = tx + tw
	} else {
		bx := x + pad
		by := cy - float32(boxSize/2)
		if !drawPart(d, trackBox, bx, by, boxSize, boxSize, state, theme) {
			boxR := min(radius*0.6, boxSize/4)
			box := rectPath(bx, by, boxSize, boxSize, boxR)
			fill := trackColor
			border := theme.Border
			if t.Checked {
				fill = accent
				if !state.Disabled {
					border = accent
				}
			}
			d.SetFillColor(fill).FillPath(box, core.NonZero)
			if theme.BorderWidth > 0 {
				d.SetStrokeColor(border).SetLineWidth(theme.BorderWidth).StrokePath(box)
			}
		}
		if t.Checked && !drawPart(d, checkBox, bx, by, boxSize, boxSize, state, theme) {
			check := new(core.Path).
				MoveTo(bx+float32(boxSize*0.22), by+float32(boxSize*0.52)).
				LineTo(bx+float32(boxSize*0.44), by+float32(boxSize*0.74)).
				LineTo(bx+float32(boxSize*0.80), by+float32(boxSize*0.28))
			d.SetStrokeColor(textColor).
				SetLineWidth(max(2, boxSize*0.12)).
				SetLineCap(core.CapRound).
				SetLineJoin(core.JoinRound).
				StrokePath(check)
		}
		indicatorRight = bx + boxSize
	}

	if t.Label != "" {
		gap := max(theme.Padding*0.75, 8)
		drawText(d, t.TextDrawer, theme, TextDrawParams{
			Text:     t.Label,
			X:        indicatorRight + gap + float32(style.offset.X),
			Y:        cy + float32(style.offset.Y),
			Font:     font,
			Color:    textColor,
			Effects:  resolveTextEffects(t.Effects, theme.TextEffects),
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			Bounds:   rect,
		})
	}
}

func (s *Slider) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := s.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(0, theme.CornerRadius)
	style := theme.widgetStyle(StyleTypeSlider, s.Variation, state)

	if !drawCustomFrame(d, rect, state, s.DrawBackground, s.FrameDrawer, s.NineSlice, nil, nil) {
		if s.Background == 0 && style.box != nil {
			style.box.drawWithState(d, rect, state, theme)
		} else if !state.Disabled && state.Pressed {
			d.SetFillColor(theme.Active).FillPath(rectPath(x, y, w, h, radius), core.NonZero)
		} else if !state.Disabled && state.Hovered {
			d.SetFillColor(theme.Hover).FillPath(rectPath(x, y, w, h, radius), core.NonZero)
		} else if s.Background != 0 && s.Background != core.Transparent {
			d.SetFillColor(s.Background).FillPath(rectPath(x, y, w, h, radius), core.NonZero)
		}
	}

	if state.Focused && !state.Disabled {
		if style.focusBox != nil {
			style.focusBox.drawWithState(d, rect, state, theme)
		} else {
			drawFocusRing(d, rect, radius, theme)
		}
	}

	textColor := theme.Text
	if state.Disabled {
		textColor = theme.DisabledText
	}
	if style.textColor != 0 {
		textColor = style.textColor
	}
	if s.TextColor != 0 && !state.Disabled {
		textColor = s.TextColor
	}
	trackColor := theme.Track
	fillColor := theme.Accent
	if state.Disabled {
		trackColor = theme.Disabled
		fillColor = theme.DisabledText
	} else if state.Pressed {
		fillColor = theme.AccentActive
	} else if state.Hovered {
		fillColor = theme.AccentHover
	}

	cy := y + float32(h/2)
	if s.Label != "" {
		font := resolveFont(s.Font, theme.styleFont(StyleTypeSlider, s.Variation), theme.TextScale)
		drawText(d, s.TextDrawer, theme, TextDrawParams{
			Text:     s.Label,
			X:        x + 4 + float32(style.offset.X),
			Y:        cy + float32(style.offset.Y),
			Font:     font,
			Color:    textColor,
			Effects:  resolveTextEffects(s.Effects, theme.TextEffects),
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			Bounds:   rect,
		})
	}
	if s.ValueText != nil {
		font := resolveFont(s.Font, theme.styleFont(StyleTypeSlider, s.Variation), theme.TextScale)
		drawText(d, s.TextDrawer, theme, TextDrawParams{
			Text:     s.ValueText(s.Value),
			X:        x + w - 4 + float32(style.offset.X),
			Y:        cy + float32(style.offset.Y),
			Font:     font,
			Color:    textColor,
			Align:    core.TextAlignEnd,
			Baseline: core.BaselineMiddle,
			Bounds:   rect,
		})
	}

	tr := s.trackRect
	if tr.Size.Width <= 0 {
		return
	}
	tx := float32(tr.Origin.X)
	tw := float32(tr.Size.Width)
	barH := clampf(h*0.28, 4, 10)
	barY := cy - float32(barH/2)
	barR := barH / 2

	if !drawPart(d, theme.partBox(StyleTypeSlider, s.Variation, StylePartTrack, state), tx, barY, tw, barH, state, theme) {
		d.SetFillColor(trackColor).FillPath(rectPath(tx, barY, tw, barH, barR), core.NonZero)
	}

	frac := s.Fraction()
	fillW := float32(tw * frac)
	if fillW > 0 && !drawPart(d, theme.partBox(StyleTypeSlider, s.Variation, StylePartFill, state), tx, barY, fillW, barH, state, theme) {
		d.SetFillColor(fillColor).FillPath(rectPath(tx, barY, fillW, barH, min(barR, fillW/2)), core.NonZero)
	}

	knobR := clampf(h*0.36, 6, 12)
	knobX := tx + fillW
	if drawPart(d, theme.partBox(StyleTypeSlider, s.Variation, StylePartThumb, state), knobX-knobR, cy-knobR, 2*knobR, 2*knobR, state, theme) {
		return
	}
	knob := new(core.Path).Arc(knobX, cy, knobR, 0, 2*math.Pi, false)
	d.SetFillColor(textColor).FillPath(knob, core.NonZero)

	knobBorder := theme.Border
	if state.Focused && !state.Disabled {
		knobBorder = theme.FocusedBorder
	}
	if knobBorder != 0 && knobBorder != core.Transparent && theme.BorderWidth > 0 {
		d.SetStrokeColor(knobBorder).SetLineWidth(theme.BorderWidth).StrokePath(knob)
	}
}

func (p *ProgressBar) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := p.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := min(resolveRadius(0, theme.CornerRadius), h/2)
	style := theme.widgetStyle(StyleTypeProgressBar, p.Variation, state)

	frac := p.Fraction()
	fill := p.FillColor
	if fill == 0 {
		fill = theme.Accent
	}
	shadedTrack := false
	if p.Material != nil && p.NineSlice != nil && p.Material.Mode != UIMaterialFill && p.Material.shadersEnabled(theme) {
		shadedTrack = p.Material.drawShaded(d, rect, state, frac, true, UniformCorners(radius), fill, theme, func(d *core.Drawing) {
			p.NineSlice.Draw(d, rect)
		})
	}
	if !shadedTrack && !drawCustomFrame(d, rect, state, p.DrawBackground, p.FrameDrawer, p.NineSlice, nil, nil) {
		if p.TrackColor == 0 && style.box != nil {
			style.box.drawWithState(d, rect, state, theme)
		} else {
			track := p.TrackColor
			if track == 0 {
				track = theme.Track
			}
			shape := rectPath(x, y, w, h, radius)
			d.SetFillColor(track).FillPath(shape, core.NonZero)
			if theme.Border != 0 && theme.Border != core.Transparent && theme.BorderWidth > 0 {
				d.SetStrokeColor(theme.Border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
			}
		}
	}

	fillW := w * frac
	fillDrawn := false
	if !shadedTrack && p.Material != nil && p.Material.Mode != UIMaterialShade && p.Material.shadersEnabled(theme) {
		if p.Material.Preset == PresetRadialCooldownGlow {
			fillDrawn = p.Material.drawFill(d, rect, state, frac, true, UniformCorners(radius), fill, theme)
		} else if fillW > 0 {
			fillRect := core.Bounds{
				Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
				Size:   core.Size{Width: core.Points(fillW), Height: core.Points(h)},
			}
			fillDrawn = p.Material.drawFill(d, fillRect, state, frac, true, UniformCorners(min(radius, fillW/2)), fill, theme)
		}
	}
	if !fillDrawn && fillW > 0 {
		// The widget's own FillColor or material fallback colour wins over the theme's fill part.
		ownFill := p.FillColor != 0
		if !shadedTrack && p.FillColor == 0 && p.Material != nil && visibleColor(p.Material.FallbackColor) {
			fill = p.Material.FallbackColor
			ownFill = true
		}
		if ownFill || !drawPart(d, theme.partBox(StyleTypeProgressBar, p.Variation, StylePartFill, state), x, y, fillW, h, state, theme) {
			d.SetFillColor(fill).FillPath(rectPath(x, y, fillW, h, min(radius, fillW/2)), core.NonZero)
		}
	}

	if p.Label != "" {
		font := resolveFont(p.Font, theme.styleFont(StyleTypeProgressBar, p.Variation), theme.TextScale)
		textColor := p.TextColor
		if textColor == 0 {
			textColor = style.textColor
		}
		if textColor == 0 {
			textColor = theme.Text
		}
		drawText(d, p.TextDrawer, theme, TextDrawParams{
			Text:     p.Label,
			X:        x + float32(w/2) + float32(style.offset.X),
			Y:        y + float32(h/2) + float32(style.offset.Y),
			Font:     font,
			Color:    textColor,
			Effects:  resolveTextEffects(p.Effects, theme.TextEffects),
			Align:    core.TextAlignCenter,
			Baseline: core.BaselineMiddle,
			Bounds:   rect,
		})
	}
}

func (s *Spacer) draw(_ *core.Drawing, _ *Theme, _ WidgetState) {}

// clipRect returns the rectangle of b that a linear fill of fraction f reveals, from the mode's edge or center outward.
func (m FillMode) clipRect(b core.Bounds, f float32) core.Bounds {
	x, y := float32(b.Origin.X), float32(b.Origin.Y)
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	f = clampf(f, 0, 1)
	switch m {
	case FillRightToLeft:
		fw := float32(w * f)
		return core.Bounds{
			Origin: core.Point{X: core.Points(x + w - fw), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(fw), Height: core.Points(h)},
		}
	case FillTopToBottom:
		return core.Bounds{
			Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(w), Height: core.Points(h * f)},
		}
	case FillBottomToTop:
		fh := float32(h * f)
		return core.Bounds{
			Origin: core.Point{X: core.Points(x), Y: core.Points(y + h - fh)},
			Size:   core.Size{Width: core.Points(w), Height: core.Points(fh)},
		}
	case FillCenterHorizontal:
		fw := float32(w * f)
		return core.Bounds{
			Origin: core.Point{X: core.Points(x + float32((w-fw)/2)), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(fw), Height: core.Points(h)},
		}
	case FillCenterVertical:
		fh := float32(h * f)
		return core.Bounds{
			Origin: core.Point{X: core.Points(x), Y: core.Points(y + float32((h-fh)/2))},
			Size:   core.Size{Width: core.Points(w), Height: core.Points(fh)},
		}
	default: // FillLeftToRight and the radial modes, which clip to a pie instead
		return core.Bounds{
			Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(w * f), Height: core.Points(h)},
		}
	}
}

// piePath returns the wedge of b that a radial fill of fraction f reveals: the center, a ray along StartAngle degrees (0 points right, positive is clockwise), and an arc sweeping Span degrees (0 defaults to 360) scaled by f. The radius reaches the corners so the wedge covers the whole rectangle.
func (p *ImageProgress) piePath(b core.Bounds, f float32) *core.Path {
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	cx, cy := float32(b.Origin.X)+float32(w/2), float32(b.Origin.Y)+float32(h/2)
	r := float32(math.Hypot(float64(w), float64(h))) / 2
	span := p.Span
	if span == 0 {
		span = 360
	}
	ccw := p.Fill == FillCounterClockwise
	a0 := float64(p.StartAngle) * math.Pi / 180
	sweep := float64(span) * float64(clampf(f, 0, 1)) * math.Pi / 180
	a1 := a0 + sweep
	if ccw {
		a1 = a0 - sweep
	}
	path := new(core.Path)
	if sweep <= 0 {
		return path
	}
	path.MoveTo(cx, cy)
	path.LineTo(cx+float32(r*float32(math.Cos(a0))), cy+float32(r*float32(math.Sin(a0))))
	path.Arc(cx, cy, r, float32(a0), float32(a1), ccw)
	path.ClosePath()
	return path
}

func (p *ImageProgress) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := p.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)

	if p.Under != nil {
		p.Under.Draw(d, rect)
	} else {
		track := p.TrackColor
		if track == 0 {
			track = theme.Track
		}
		d.SetFillColor(track).FillPath(rectPath(x, y, w, h, 0), core.NonZero)
	}

	frac := p.Fraction()
	fill := p.FillColor
	if fill == 0 {
		fill = theme.Accent
	}
	if p.Material != nil && p.Material.Preset == PresetRadialCooldownGlow && p.Material.shadersEnabled(theme) {
		if p.Progress != nil && p.Material.Mode != UIMaterialFill {
			if p.Material.drawShaded(d, rect, state, frac, true, CornerRadii{}, fill, theme, func(d *core.Drawing) {
				p.Progress.Draw(d, rect)
			}) {
				if p.Over != nil {
					p.Over.Draw(d, rect)
				}
				return
			}
		} else if p.Material.Mode != UIMaterialShade {
			if p.Material.drawFill(d, rect, state, frac, true, CornerRadii{}, fill, theme) {
				if p.Over != nil {
					p.Over.Draw(d, rect)
				}
				return
			}
		}
	}
	if frac > 0 {
		var clip *core.Path
		if p.Fill.radial() {
			clip = p.piePath(rect, frac)
		} else {
			cr := p.Fill.clipRect(rect, frac)
			clip = rectPath(
				float32(cr.Origin.X), float32(cr.Origin.Y),
				float32(cr.Size.Width), float32(cr.Size.Height), 0)
		}
		d.Save()
		d.ClipPath(clip, core.NonZero)
		if p.Progress != nil {
			if p.Material == nil || p.Material.Mode == UIMaterialFill || !p.Material.drawShaded(d, rect, state, frac, true, CornerRadii{}, fill, theme, func(d *core.Drawing) {
				p.Progress.Draw(d, rect)
			}) {
				if p.Material == nil || p.Material.Mode != UIMaterialFill || !p.Material.drawFill(d, rect, state, frac, true, CornerRadii{}, fill, theme) {
					p.Progress.Draw(d, rect)
				}
			}
		} else {
			if p.Material == nil || p.Material.Mode == UIMaterialShade || !p.Material.drawFill(d, rect, state, frac, true, CornerRadii{}, fill, theme) {
				if p.FillColor == 0 && p.Material != nil && visibleColor(p.Material.FallbackColor) {
					fill = p.Material.FallbackColor
				}
				d.SetFillColor(fill).FillPath(rectPath(x, y, w, h, 0), core.NonZero)
			}
		}
		d.Restore()
	}

	if p.Over != nil {
		p.Over.Draw(d, rect)
	}
}

func (l *List) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := l.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(0, theme.CornerRadius)

	if !drawCustomFrame(d, rect, state, l.DrawBackground, l.FrameDrawer, l.NineSlice, nil, nil) {
		panelBox := theme.widgetStyle(StyleTypePanel, "", state).box
		if !drawStyledFrame(d, rect, state, theme, panelBox, theme.PanelFrame, theme.FrameDrawer) {
			bg := theme.PanelBackground
			if state.Disabled {
				bg = theme.Disabled
			}
			shape := rectPath(x, y, w, h, radius)
			d.SetFillColor(bg).FillPath(shape, core.NonZero)
			if theme.PanelBorder != 0 && theme.PanelBorder != core.Transparent && theme.BorderWidth > 0 {
				d.SetStrokeColor(theme.PanelBorder).SetLineWidth(theme.BorderWidth).StrokePath(shape)
			}
		}
	}

	font := resolveFont(l.Font, theme.styleFont(StyleTypeList, l.Variation), theme.TextScale)
	itemR := min(radius*0.75, 4)
	padX := max(theme.Padding*0.6, 6)

	for i, item := range l.Items {
		if i >= len(l.itemRects) {
			break
		}
		ir := l.itemRects[i]
		iw, ih := float32(ir.Size.Width), float32(ir.Size.Height)
		if iw <= 0 || ih <= 0 {
			continue
		}
		ix, iy := float32(ir.Origin.X), float32(ir.Origin.Y)
		selected := i == l.Selected
		rowHovered := !state.Disabled && ((l.hoveredOne == i+1) || (state.Hovered && l.hoveredOne == 0 && selected))
		rowPressed := !state.Disabled && ((l.pressedOne == i+1) || (state.Pressed && l.pressedOne == 0 && selected))
		rowState := WidgetState{
			Disabled: state.Disabled,
			Hovered:  rowHovered,
			Pressed:  rowPressed || (selected && !state.Disabled && !rowHovered),
		}
		rowStyle := theme.widgetStyle(StyleTypeList, l.Variation, rowState)

		fill := theme.Background
		textColor := theme.Text
		switch {
		case state.Disabled:
			fill = theme.Disabled
			textColor = theme.DisabledText
		case rowPressed && selected:
			fill = theme.AccentActive
		case rowPressed:
			fill = theme.Active
		case rowHovered && selected:
			fill = theme.AccentHover
		case rowHovered:
			fill = theme.Hover
		case selected:
			fill = theme.Accent
		}
		if rowStyle.textColor != 0 {
			textColor = rowStyle.textColor
		}

		if rowStyle.box != nil {
			rowStyle.box.drawWithState(d, ir, rowState, theme)
		} else {
			d.SetFillColor(fill).FillPath(rectPath(ix, iy, iw, ih, itemR), core.NonZero)
		}
		if item != "" {
			drawText(d, l.TextDrawer, theme, TextDrawParams{
				Text:     item,
				X:        ix + padX + float32(rowStyle.offset.X),
				Y:        iy + float32(ih/2) + float32(rowStyle.offset.Y),
				Font:     font,
				Color:    textColor,
				Effects:  resolveTextEffects(l.Effects, theme.TextEffects),
				Align:    core.TextAlignStart,
				Baseline: core.BaselineMiddle,
				Bounds:   ir,
			})
		}
	}

	if state.Focused && !state.Disabled {
		if focusBox := theme.widgetStyle(StyleTypeList, l.Variation, state).focusBox; focusBox != nil {
			focusBox.drawWithState(d, rect, state, theme)
		} else {
			drawFocusRing(d, rect, radius, theme)
		}
	}
}
