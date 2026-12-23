package gamewidget

import (
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

type spinPart uint8

const (
	spinPartNone spinPart = iota
	spinPartDec
	spinPartField
	spinPartInc
)

// SpinBox is a focusable numeric stepper with -/+ buttons, mouse wheel stepping,
// keyboard/gamepad stepping, and optional direct numeric text entry.
type SpinBox struct {
	Value float64
	// Min and Max bound Value; when both are 0 the range defaults to [0, 100], and inverted bounds are swapped.
	Min float64
	Max float64
	// Step is the increment per step (<= 0 or non-finite defaults to 1).
	Step float64
	// Precision is the number of decimal digits formatted (clamped to [0, 8]).
	Precision int
	Prefix    string
	Suffix    string
	// Wrap wraps Value from Max to Min (and Min to Max) when stepping past range bounds.
	Wrap bool
	// Editable enables direct keyboard numeric entry in the field; nil defaults to true.
	Editable *bool
	OnChange func(value float64)
	Disabled bool
	// Variation names a Theme.Styles entry (extending StyleTypeTextField) that styles the input box.
	Variation      string
	Font           core.Font
	Effects        text.TextEffects
	TextColor      core.Color
	Background     core.Color
	Border         core.Color
	CornerRadius   float32
	Padding        core.Edges
	FocusOrder     int
	Nav            NavOverrides
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	Backdrop       *BackdropEffect
	TextDrawer     TextDrawer
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds      core.Bounds
	decRect     core.Bounds
	fieldRect   core.Bounds
	incRect     core.Bounds
	editing     bool
	editBuf     string
	hoveredPart spinPart
	pressedPart spinPart
}

// NewSpinBox returns a SpinBox configured for [minVal, maxVal] with step.
func NewSpinBox(minVal, maxVal, step float64) *SpinBox {
	return &SpinBox{
		Min:   minVal,
		Max:   maxVal,
		Step:  step,
		Value: minVal,
	}
}

// Bounds returns the spin box's laid-out rectangle.
func (s *SpinBox) Bounds() core.Bounds { return s.bounds }

// DecrementBounds returns the laid-out rectangle of the decrement button.
func (s *SpinBox) DecrementBounds() core.Bounds { return s.decRect }

// FieldBounds returns the laid-out rectangle of the value field.
func (s *SpinBox) FieldBounds() core.Bounds { return s.fieldRect }

// IncrementBounds returns the laid-out rectangle of the increment button.
func (s *SpinBox) IncrementBounds() core.Bounds      { return s.incRect }
func (s *SpinBox) widgetTransform() *Transform       { return &s.Transform }
func (s *SpinBox) widgetBackdrop() *BackdropEffect   { return s.Backdrop }
func (s *SpinBox) contextMenuFunc() func(core.Point) { return s.OnContextMenu }
func (s *SpinBox) focusOrder() int                   { return s.FocusOrder }

func (s *SpinBox) spec() layoutSpec {
	return layoutSpec{
		Width:     s.Width,
		Height:    s.Height,
		MinWidth:  s.MinWidth,
		MinHeight: s.MinHeight,
		Flex:      s.Flex,
		Align:     s.Align,
		Hidden:    s.Hidden,
	}
}

func (s *SpinBox) focusable() bool         { return !s.Disabled && !s.Hidden }
func (s *SpinBox) childWidgets() []Widget  { return nil }
func (s *SpinBox) setBounds(r core.Bounds) { s.bounds = r }

// IsEditable reports whether direct keyboard typing is enabled on s.
func (s *SpinBox) IsEditable() bool {
	if s == nil || s.Disabled {
		return false
	}
	if s.Editable != nil && !*s.Editable {
		return false
	}
	return true
}

func sanitizeRangeBound(v, fallback float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fallback
	}
	return v
}

func (s *SpinBox) boundsRange() (float64, float64) {
	if s.Min == 0 && s.Max == 0 {
		return 0, 100
	}
	minV := sanitizeRangeBound(s.Min, 0)
	maxV := sanitizeRangeBound(s.Max, minV)
	if maxV < minV {
		return maxV, minV
	}
	return minV, maxV
}

func (s *SpinBox) effectiveStep() float64 {
	if !math.IsNaN(s.Step) && !math.IsInf(s.Step, 0) && s.Step > 0 {
		return s.Step
	}
	return 1
}

func (s *SpinBox) effectivePrecision() int {
	if s.Precision <= 0 {
		return 0
	}
	if s.Precision > 8 {
		return 8
	}
	return s.Precision
}

func (s *SpinBox) clampedValue() float64 {
	minV, maxV := s.boundsRange()
	v := s.Value
	if math.IsNaN(v) || math.IsInf(v, -1) {
		return minV
	}
	if math.IsInf(v, 1) {
		return maxV
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func (s *SpinBox) roundForStep(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	roundScaled := func(val, scale float64) float64 {
		scaled := val * scale
		if math.IsInf(scaled, 0) || math.IsNaN(scaled) {
			return val
		}
		r := math.Round(scaled) / scale
		if r == 0 {
			return 0
		}
		return r
	}
	prec := s.effectivePrecision()
	if prec > 0 {
		return roundScaled(v, math.Pow10(prec))
	}
	step := s.effectiveStep()
	if math.Abs(step-math.Round(step)) < 1e-9 {
		r := math.Round(v)
		if r == 0 {
			return 0
		}
		return r
	}
	if step < 1e-6 {
		return v
	}
	return roundScaled(v, 1e6)
}

// DisplayText returns the formatted string displayed in the value field (or the in-progress edit buffer while typing).
func (s *SpinBox) DisplayText() string {
	if s == nil {
		return ""
	}
	if s.editing {
		return s.editBuf
	}
	num := strconv.FormatFloat(s.clampedValue(), 'f', s.effectivePrecision(), 64)
	return s.Prefix + num + s.Suffix
}

// SetValue clamps v into [Min, Max], updates Value, clears active text editing, and invokes OnChange if Value changed.
// Non-finite values (NaN, ±Inf) are rejected without modifying Value.
func (s *SpinBox) SetValue(v float64) bool {
	if s == nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return false
	}
	minV, maxV := s.boundsRange()
	if v < minV {
		v = minV
	} else if v > maxV {
		v = maxV
	}
	if v == 0 {
		v = 0
	}
	prev := s.Value
	prevInvalid := math.IsNaN(prev) || math.IsInf(prev, 0)
	s.editing = false
	s.editBuf = ""
	if !prevInvalid && prev == v {
		return false
	}
	s.Value = v
	if s.OnChange != nil {
		s.OnChange(v)
	}
	return true
}

// StepBy increments or decrements Value by steps * Step, respecting Wrap, Min, and Max.
func (s *SpinBox) StepBy(steps float64) bool {
	if s == nil || s.Disabled || math.IsNaN(steps) || math.IsInf(steps, 0) || steps == 0 {
		return false
	}
	if s.editing {
		s.commitEdit()
	}
	minV, maxV := s.boundsRange()
	cur := s.clampedValue()
	delta := float64(steps * s.effectiveStep())
	next := s.roundForStep(cur + delta)
	const eps = 1e-9
	if s.Wrap && maxV > minV {
		if steps > 0 && (cur >= maxV-eps || next > maxV+eps) {
			next = minV
		} else if steps < 0 && (cur <= minV+eps || next < minV-eps) {
			next = maxV
		}
	}
	return s.SetValue(next)
}

func (s *SpinBox) commitEdit() bool {
	if !s.editing {
		return false
	}
	raw := strings.TrimSpace(s.editBuf)
	if s.Prefix != "" {
		raw = strings.TrimPrefix(raw, s.Prefix)
	}
	if s.Suffix != "" {
		raw = strings.TrimSuffix(raw, s.Suffix)
	}
	raw = strings.TrimSpace(raw)
	s.editing = false
	s.editBuf = ""
	if raw == "" {
		return false
	}
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return false
	}
	return s.SetValue(parsed)
}

func (s *SpinBox) cancelEdit() {
	s.editing = false
	s.editBuf = ""
}

// OnWheel increments on positive Delta.Y and decrements on negative Delta.Y.
func (s *SpinBox) OnWheel(ev core.WheelEvent) bool {
	if s == nil || s.Disabled || s.Hidden {
		return false
	}
	dy := float32(ev.Delta.Y)
	if !isFinite32(dy) || dy == 0 {
		return false
	}
	if dy > 0 {
		s.StepBy(1)
	} else {
		s.StepBy(-1)
	}
	return true
}

func (s *SpinBox) partAt(p core.Point) spinPart {
	if s.decRect.Contains(p) {
		return spinPartDec
	}
	if s.incRect.Contains(p) {
		return spinPartInc
	}
	if s.fieldRect.Contains(p) {
		return spinPartField
	}
	return spinPartNone
}

func (s *SpinBox) handlePointerMove(local core.Point) {
	s.hoveredPart = s.partAt(local)
}

func (s *SpinBox) handlePointerDown(local core.Point) {
	part := s.partAt(local)
	s.hoveredPart = part
	s.pressedPart = part
	if part == spinPartField && s.IsEditable() {
		if !s.editing {
			s.editing = true
			s.editBuf = strconv.FormatFloat(s.clampedValue(), 'f', s.effectivePrecision(), 64)
		}
	}
}

func (s *SpinBox) handlePointerUp(local core.Point) {
	pressed := s.pressedPart
	s.pressedPart = spinPartNone
	if s.Disabled {
		return
	}
	cur := s.partAt(local)
	s.hoveredPart = cur
	if pressed == spinPartDec && cur == spinPartDec {
		s.StepBy(-1)
	} else if pressed == spinPartInc && cur == spinPartInc {
		s.StepBy(1)
	}
}

func (s *SpinBox) handleKeyDown(ev core.KeyEvent) bool {
	if s.Disabled || s.Hidden {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(ev.Key))
	if ev.Key == " " {
		key = "space"
	}
	switch key {
	case "up", "arrowup":
		return s.StepBy(1) || true
	case "down", "arrowdown":
		return s.StepBy(-1) || true
	case "pageup":
		return s.StepBy(10) || true
	case "pagedown":
		return s.StepBy(-10) || true
	case "home":
		if s.editing {
			return true
		}
		minV, _ := s.boundsRange()
		s.SetValue(minV)
		return true
	case "end":
		if s.editing {
			return true
		}
		_, maxV := s.boundsRange()
		s.SetValue(maxV)
		return true
	case "left", "arrowleft", "right", "arrowright", "space", " ":
		if s.editing {
			return true
		}
		return false
	case "enter", "return":
		if s.editing {
			s.commitEdit()
			return true
		}
		if s.IsEditable() {
			s.editing = true
			s.editBuf = strconv.FormatFloat(s.clampedValue(), 'f', s.effectivePrecision(), 64)
			return true
		}
		return false
	case "escape", "esc":
		if s.editing {
			s.cancelEdit()
			return true
		}
		return false
	case "backspace":
		if s.IsEditable() {
			if !s.editing {
				s.editing = true
				s.editBuf = strconv.FormatFloat(s.clampedValue(), 'f', s.effectivePrecision(), 64)
			}
			if len(s.editBuf) > 0 {
				s.editBuf = s.editBuf[:len(s.editBuf)-1]
			}
			return true
		}
		return false
	}

	if !s.IsEditable() || ev.Modifiers.Control || ev.Modifiers.Platform || ev.Modifiers.Alt {
		return false
	}
	if len(ev.Key) == 1 {
		ch := ev.Key[0]
		if (ch >= '0' && ch <= '9') || ch == '.' || ch == '-' || ch == '+' {
			if !s.editing {
				s.editing = true
				s.editBuf = ""
			}
			s.editBuf += ev.Key
			return true
		}
	}
	return false
}

func (s *SpinBox) measure(theme *Theme) core.Size {
	th := resolveTheme(theme)
	font := resolveFont(s.Font, th.styleFont(StyleTypeTextField, s.Variation), th.TextScale)
	minV, maxV := s.boundsRange()
	prec := s.effectivePrecision()
	tMin := s.Prefix + strconv.FormatFloat(minV, 'f', prec, 64) + s.Suffix
	tMax := s.Prefix + strconv.FormatFloat(maxV, 'f', prec, 64) + s.Suffix
	wMin, th1 := measureText(tMin, font, &th)
	wMax, _ := measureText(tMax, font, &th)
	curW, _ := measureText(s.DisplayText(), font, &th)
	textW := max(max(wMin, wMax), max(curW, 48))
	padX := float32(s.Padding.Left + s.Padding.Right)
	padY := float32(s.Padding.Top + s.Padding.Bottom)
	if padX <= 0 {
		padX = max(th.Padding, 8)
	}
	if padY <= 0 {
		padY = max(th.Padding*0.5, 6)
	}
	prefH := max(th1+padY*2, 32)
	btnW := clampf(prefH, 24, 36)
	prefW := textW + padX*2 + 2*btnW
	return applySizeConstraints(prefW, prefH, s.spec())
}

func (s *SpinBox) layout(bounds core.Bounds, _ *Theme) {
	s.bounds = bounds
	bx, by, bw, bh := sanitizeBounds(bounds)
	if bw <= 0 || bh <= 0 {
		s.decRect = core.Bounds{}
		s.fieldRect = core.Bounds{}
		s.incRect = core.Bounds{}
		return
	}
	btnW := min(clampf(bh, 24, 36), bw/3)
	s.decRect = core.Bounds{
		Origin: core.Point{X: core.Points(bx), Y: core.Points(by)},
		Size:   core.Size{Width: core.Points(btnW), Height: core.Points(bh)},
	}
	s.fieldRect = core.Bounds{
		Origin: core.Point{X: core.Points(bx + btnW), Y: core.Points(by)},
		Size:   core.Size{Width: core.Points(max(0, bw-2*btnW)), Height: core.Points(bh)},
	}
	s.incRect = core.Bounds{
		Origin: core.Point{X: core.Points(bx + bw - btnW), Y: core.Points(by)},
		Size:   core.Size{Width: core.Points(btnW), Height: core.Points(bh)},
	}
}

func (s *SpinBox) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	th := resolveTheme(theme)
	theme = &th
	rect := s.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(s.CornerRadius, theme.CornerRadius)
	style := theme.widgetStyle(StyleTypeTextField, s.Variation, state)

	if s.Backdrop.Active() {
		drawBackdropSurface(d, theme, rect, UniformCorners(radius), s.Backdrop, 1)
	}
	if !drawCustomFrame(d, rect, state, s.DrawBackground, s.FrameDrawer, s.NineSlice, nil, nil) {
		var box *StyleBox
		if s.Background == 0 && !s.Backdrop.Active() {
			box = style.box
		}
		if !drawStyledFrame(d, rect, state, theme, box, nil, theme.FrameDrawer) {
			bg := s.Background
			if bg == 0 {
				bg = theme.Track
			}
			if state.Disabled {
				bg = theme.Disabled
			}
			border := s.Border
			if border == 0 {
				border = theme.Border
			}
			if s.editing && !state.Disabled {
				border = theme.Accent
			}
			shape := rectPath(x, y, w, h, radius)
			if visibleColor(bg) {
				d.SetFillColor(bg).FillPath(shape, core.NonZero)
			}
			if visibleColor(border) && theme.BorderWidth > 0 {
				d.SetStrokeColor(border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
			}
		}
	}

	font := resolveFont(s.Font, theme.styleFont(StyleTypeTextField, s.Variation), theme.TextScale)
	textColor := theme.Text
	if state.Disabled {
		textColor = theme.DisabledText
	} else if style.textColor != 0 {
		textColor = style.textColor
	} else if s.TextColor != 0 {
		textColor = s.TextColor
	}

	drawStepBtn := func(br core.Bounds, part spinPart, sym string) {
		bw, bh := float32(br.Size.Width), float32(br.Size.Height)
		if bw <= 0 || bh <= 0 {
			return
		}
		bx, by := float32(br.Origin.X), float32(br.Origin.Y)
		btnState := WidgetState{
			Hovered:  !state.Disabled && state.Hovered && s.hoveredPart == part,
			Pressed:  !state.Disabled && s.pressedPart == part,
			Disabled: state.Disabled,
		}
		btnStyle := theme.widgetStyle(StyleTypeButton, "", btnState)
		if btnStyle.box != nil {
			btnStyle.box.drawWithState(d, br, btnState, theme)
		} else {
			fill := theme.Background
			switch {
			case btnState.Disabled:
				fill = theme.Disabled
			case btnState.Pressed:
				fill = theme.Active
			case btnState.Hovered:
				fill = theme.Hover
			}
			d.SetFillColor(fill).FillPath(rectPath(bx, by, bw, bh, min(radius, min(bw, bh)/2)), core.NonZero)
		}
		drawText(d, s.TextDrawer, theme, TextDrawParams{
			Text:     sym,
			X:        bx + float32(bw/2),
			Y:        by + float32(bh/2),
			Font:     font,
			Color:    textColor,
			Effects:  resolveTextEffects(s.Effects, theme.TextEffects),
			Align:    core.TextAlignCenter,
			Baseline: core.BaselineMiddle,
			Bounds:   br,
		})
	}

	drawStepBtn(s.decRect, spinPartDec, "-")
	drawStepBtn(s.incRect, spinPartInc, "+")

	fr := s.fieldRect
	if fr.Size.Width > 0 && fr.Size.Height > 0 {
		fx, fy := float32(fr.Origin.X), float32(fr.Origin.Y)
		fw, fh := float32(fr.Size.Width), float32(fr.Size.Height)
		disp := s.DisplayText()
		if s.editing && !state.Disabled {
			disp += "|"
		}
		drawText(d, s.TextDrawer, theme, TextDrawParams{
			Text:     disp,
			X:        fx + float32(fw/2) + float32(style.offset.X),
			Y:        fy + float32(fh/2) + float32(style.offset.Y),
			Font:     font,
			Color:    textColor,
			Effects:  resolveTextEffects(s.Effects, theme.TextEffects),
			Align:    core.TextAlignCenter,
			Baseline: core.BaselineMiddle,
			MaxWidth: max(0, fw-6),
			Bounds:   fr,
		})
	}

	if state.Focused && !state.Disabled {
		if style.focusBox != nil {
			style.focusBox.drawWithState(d, rect, state, theme)
		} else {
			drawFocusRing(d, rect, radius, theme)
		}
	}
}
