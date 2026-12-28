package gamewidget

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/keyname"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// ColorPickerPart identifies the active sub-control of a ColorPicker for pointer dragging and keyboard/gamepad navigation.
type ColorPickerPart uint8

const (
	ColorPartSV ColorPickerPart = iota
	ColorPartHue
	ColorPartAlpha
	ColorPartHex
	ColorPartPresets
)

// ColorPicker is an interactive HSV/RGB(A) color selector with a 2D saturation-value square,
// hue bar, optional alpha slider, hex display/editor, and preset swatches.
type ColorPicker struct {
	Color     core.Color
	ShowAlpha bool
	// ShowHex displays and allows editing the #RRGGBB / #RRGGBBAA hex value; nil defaults to true.
	ShowHex  *bool
	Presets  []core.Color
	OnChange func(color core.Color)
	Disabled bool
	// Variation names a panel variation in Theme.Styles drawn as this picker's frame.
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

	bounds       core.Bounds
	svRect       core.Bounds
	hueRect      core.Bounds
	alphaRect    core.Bounds
	previewRect  core.Bounds
	hexRect      core.Bounds
	presetRects  []core.Bounds
	hue          float32
	sat          float32
	val          float32
	alpha        float32
	syncedColor  core.Color
	hasSynced    bool
	activePart   ColorPickerPart
	dragPart     ColorPickerPart
	dragging     bool
	editingHex   bool
	hexBuf       string
	presetCursor int
}

// NewColorPicker returns a ColorPicker initialized with initial color.
func NewColorPicker(initial core.Color) *ColorPicker {
	if initial == 0 {
		initial = core.RGB(0xffffff)
	}
	return &ColorPicker{Color: initial}
}

// Bounds returns the color picker's laid-out rectangle.
func (cp *ColorPicker) Bounds() core.Bounds { return cp.bounds }

// SVBounds returns the laid-out rectangle of the saturation-value square.
func (cp *ColorPicker) SVBounds() core.Bounds { return cp.svRect }

// HueBounds returns the laid-out rectangle of the hue slider.
func (cp *ColorPicker) HueBounds() core.Bounds { return cp.hueRect }

// AlphaBounds returns the laid-out rectangle of the alpha slider.
func (cp *ColorPicker) AlphaBounds() core.Bounds { return cp.alphaRect }

// PreviewBounds returns the laid-out rectangle of the color preview swatch.
func (cp *ColorPicker) PreviewBounds() core.Bounds { return cp.previewRect }

// HexBounds returns the laid-out rectangle of the hex color field.
func (cp *ColorPicker) HexBounds() core.Bounds            { return cp.hexRect }
func (cp *ColorPicker) widgetTransform() *Transform       { return &cp.Transform }
func (cp *ColorPicker) widgetBackdrop() *BackdropEffect   { return cp.Backdrop }
func (cp *ColorPicker) contextMenuFunc() func(core.Point) { return cp.OnContextMenu }
func (cp *ColorPicker) focusOrder() int                   { return cp.FocusOrder }

// PresetBounds returns the laid-out rectangle for preset index, or zero bounds if out of range.
func (cp *ColorPicker) PresetBounds(index int) core.Bounds {
	if cp == nil || index < 0 || index >= len(cp.presetRects) {
		return core.Bounds{}
	}
	return cp.presetRects[index]
}

func (cp *ColorPicker) spec() layoutSpec {
	return layoutSpec{
		Width:     cp.Width,
		Height:    cp.Height,
		MinWidth:  cp.MinWidth,
		MinHeight: cp.MinHeight,
		Flex:      cp.Flex,
		Align:     cp.Align,
		Hidden:    cp.Hidden,
	}
}

func (cp *ColorPicker) focusable() bool         { return !cp.Disabled && !cp.Hidden }
func (cp *ColorPicker) childWidgets() []Widget  { return nil }
func (cp *ColorPicker) setBounds(r core.Bounds) { cp.bounds = r }

// IsShowHex reports whether the hex color readout/editor is shown.
func (cp *ColorPicker) IsShowHex() bool {
	return cp == nil || cp.ShowHex == nil || *cp.ShowHex
}

// ActivePart returns the currently active keyboard/gamepad sub-part.
func (cp *ColorPicker) ActivePart() ColorPickerPart {
	if cp == nil {
		return ColorPartSV
	}
	return cp.activePart
}

// SetActivePart selects the active keyboard/gamepad sub-part.
func (cp *ColorPicker) SetActivePart(part ColorPickerPart) {
	if cp == nil {
		return
	}
	if part == ColorPartAlpha && !cp.ShowAlpha {
		part = ColorPartSV
	}
	if part == ColorPartHex && !cp.IsShowHex() {
		part = ColorPartSV
	}
	if part == ColorPartPresets && len(cp.Presets) == 0 {
		part = ColorPartSV
	}
	cp.activePart = part
	if part != ColorPartHex {
		cp.editingHex = false
	}
}

func (cp *ColorPicker) syncFromColor() {
	c := cp.Color
	if !cp.hasSynced && c == 0 {
		c = core.RGB(0xffffff)
		cp.Color = c
	}
	if !cp.ShowAlpha {
		c = c | 0xff
		cp.Color = c
	}
	if cp.hasSynced && c == cp.syncedColor {
		return
	}
	h, s, v, a := colorToHSV(c)
	// Keep existing hue if converting an achromatic color after initial sync.
	if cp.hasSynced && (s == 0 || v == 0) {
		h = cp.hue
	}
	cp.hue, cp.sat, cp.val, cp.alpha = h, s, v, a
	cp.syncedColor = c
	cp.hasSynced = true
}

// HSV returns the picker's current (hue in [0,360], saturation in [0,1], value in [0,1], alpha in [0,1]).
func (cp *ColorPicker) HSV() (h, s, v, a float32) {
	if cp == nil {
		return 0, 0, 1, 1
	}
	cp.syncFromColor()
	return cp.hue, cp.sat, cp.val, cp.alpha
}

// SetColor updates Color (forcing opaque alpha when ShowAlpha is false), syncs HSV, and calls OnChange on change.
func (cp *ColorPicker) SetColor(c core.Color) bool {
	if cp == nil {
		return false
	}
	cp.syncFromColor()
	if !cp.ShowAlpha {
		c = c | 0xff
	}
	prev := cp.Color
	h, s, v, a := colorToHSV(c)
	if s == 0 || v == 0 {
		h = cp.hue
	}
	cp.hue, cp.sat, cp.val, cp.alpha = h, s, v, a
	cp.Color = c
	cp.syncedColor = c
	cp.hasSynced = true
	cp.editingHex = false
	cp.hexBuf = ""
	if c == prev {
		return false
	}
	if cp.OnChange != nil {
		cp.OnChange(c)
	}
	return true
}

// SetHSV sets the picker's HSVA components (rejecting NaN/Inf inputs and clamping to valid ranges) and invokes OnChange on color change.
func (cp *ColorPicker) SetHSV(h, s, v, a float32) bool {
	if cp == nil || !isFinite32(h) || !isFinite32(s) || !isFinite32(v) || !isFinite32(a) {
		return false
	}
	cp.syncFromColor()
	if h < 0 || h > 360 {
		h = float32(math.Mod(float64(h), 360))
		if h < 0 {
			h += 360
		}
	}
	s = clampf(s, 0, 1)
	v = clampf(v, 0, 1)
	if !cp.ShowAlpha {
		a = 1
	} else {
		a = clampf(a, 0, 1)
	}
	prev := cp.Color
	prevHue := cp.hue
	next := hsvToColor(h, s, v, a)
	cp.hue, cp.sat, cp.val, cp.alpha = h, s, v, a
	cp.Color = next
	cp.syncedColor = next
	cp.hasSynced = true
	if next == prev {
		return h != prevHue
	}
	if cp.OnChange != nil {
		cp.OnChange(next)
	}
	return true
}

// Hex returns the lowercase hex representation ("#rrggbb" or "#rrggbbaa" when ShowAlpha is true).
func (cp *ColorPicker) Hex() string {
	if cp == nil {
		return "#ffffff"
	}
	cp.syncFromColor()
	return formatColorHex(cp.Color, cp.ShowAlpha)
}

// SetHex parses a hex string (#RGB, #RGBA, #RRGGBB, or #RRGGBBAA, with or without '#') and updates Color.
func (cp *ColorPicker) SetHex(raw string) bool {
	if cp == nil {
		return false
	}
	c, ok := parseColorHex(raw)
	if !ok {
		return false
	}
	return cp.SetColor(c)
}

func formatColorHex(c core.Color, includeAlpha bool) string {
	r := byte((c >> 24) & 0xff)
	g := byte((c >> 16) & 0xff)
	b := byte((c >> 8) & 0xff)
	a := byte(c & 0xff)
	if includeAlpha {
		return fmt.Sprintf("#%02x%02x%02x%02x", r, g, b, a)
	}
	return fmt.Sprintf("#%02x%02x%02x", r, g, b)
}

func parseColorHex(raw string) (core.Color, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "#")
	switch len(s) {
	case 3:
		v, err := strconv.ParseUint(s, 16, 16)
		if err != nil {
			return 0, false
		}
		r := uint32((v>>8)&0xf) * 17
		g := uint32((v>>4)&0xf) * 17
		b := uint32(v&0xf) * 17
		return core.Color(r<<24 | g<<16 | b<<8 | 0xff), true
	case 4:
		v, err := strconv.ParseUint(s, 16, 16)
		if err != nil {
			return 0, false
		}
		r := uint32((v>>12)&0xf) * 17
		g := uint32((v>>8)&0xf) * 17
		b := uint32((v>>4)&0xf) * 17
		a := uint32(v&0xf) * 17
		return core.Color(r<<24 | g<<16 | b<<8 | a), true
	case 6:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return 0, false
		}
		return core.Color(uint32(v)<<8 | 0xff), true
	case 8:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return 0, false
		}
		return core.Color(uint32(v)), true
	default:
		return 0, false
	}
}

func colorToHSV(c core.Color) (h, s, v, a float32) {
	r := float64((c>>24)&0xff) / 255.0
	g := float64((c>>16)&0xff) / 255.0
	b := float64((c>>8)&0xff) / 255.0
	a = float32(c&0xff) / 255.0

	maxC := max(r, max(g, b))
	minC := min(r, min(g, b))
	delta := maxC - minC

	v = float32(maxC)
	if maxC > 0 {
		s = float32(delta / maxC)
	}
	if delta > 1e-9 {
		var hf float64
		switch maxC {
		case r:
			hf = math.Mod((g-b)/delta, 6)
		case g:
			hf = (b-r)/delta + 2
		default:
			hf = (r-g)/delta + 4
		}
		hf = float64(hf * 60)
		if hf < 0 {
			hf += 360
		}
		h = float32(hf)
	}
	return h, s, v, a
}

func hsvToColor(h, s, v, a float32) core.Color {
	hf := math.Mod(float64(h), 360)
	if hf < 0 {
		hf += 360
	}
	sf := float64(clampf(s, 0, 1))
	vf := float64(clampf(v, 0, 1))
	af := float64(clampf(a, 0, 1))

	c := float64(vf * sf)
	x := c * (1 - math.Abs(math.Mod(hf/60.0, 2)-1))
	m := vf - c
	var r1, g1, b1 float64
	switch {
	case hf < 60:
		r1, g1, b1 = c, x, 0
	case hf < 120:
		r1, g1, b1 = x, c, 0
	case hf < 180:
		r1, g1, b1 = 0, c, x
	case hf < 240:
		r1, g1, b1 = 0, x, c
	case hf < 300:
		r1, g1, b1 = x, 0, c
	default:
		r1, g1, b1 = c, 0, x
	}
	r8 := uint32(clampf(float32(math.Round((r1+m)*255)), 0, 255))
	g8 := uint32(clampf(float32(math.Round((g1+m)*255)), 0, 255))
	b8 := uint32(clampf(float32(math.Round((b1+m)*255)), 0, 255))
	a8 := uint32(clampf(float32(math.Round(af*255)), 0, 255))
	return core.Color(r8<<24 | g8<<16 | b8<<8 | a8)
}

func (cp *ColorPicker) beginPointer(local core.Point) bool {
	if cp.Disabled || cp.Hidden {
		return false
	}
	cp.syncFromColor()
	if cp.svRect.Contains(local) {
		cp.editingHex = false
		cp.activePart = ColorPartSV
		cp.dragPart = ColorPartSV
		cp.dragging = true
		cp.applyDragPoint(local)
		return true
	}
	if cp.hueRect.Contains(local) {
		cp.editingHex = false
		cp.activePart = ColorPartHue
		cp.dragPart = ColorPartHue
		cp.dragging = true
		cp.applyDragPoint(local)
		return true
	}
	if cp.ShowAlpha && cp.alphaRect.Contains(local) {
		cp.editingHex = false
		cp.activePart = ColorPartAlpha
		cp.dragPart = ColorPartAlpha
		cp.dragging = true
		cp.applyDragPoint(local)
		return true
	}
	if cp.IsShowHex() && cp.hexRect.Contains(local) {
		cp.activePart = ColorPartHex
		cp.editingHex = true
		cp.hexBuf = cp.Hex()
		return false
	}
	for i, pr := range cp.presetRects {
		if i < len(cp.Presets) && pr.Contains(local) {
			cp.editingHex = false
			cp.activePart = ColorPartPresets
			cp.presetCursor = i
			cp.SetColor(cp.Presets[i])
			return false
		}
	}
	if cp.editingHex {
		cp.commitHexEdit()
	}
	return false
}

func (cp *ColorPicker) updateDrag(local core.Point) {
	if !cp.dragging || cp.Disabled || cp.Hidden {
		cp.dragging = false
		return
	}
	cp.applyDragPoint(local)
}

func (cp *ColorPicker) applyDragPoint(local core.Point) {
	cp.syncFromColor()
	switch cp.dragPart {
	case ColorPartSV:
		if cp.svRect.Size.Width <= 0 || cp.svRect.Size.Height <= 0 {
			return
		}
		tx := clampf((float32(local.X)-float32(cp.svRect.Origin.X))/float32(cp.svRect.Size.Width), 0, 1)
		ty := clampf((float32(local.Y)-float32(cp.svRect.Origin.Y))/float32(cp.svRect.Size.Height), 0, 1)
		cp.SetHSV(cp.hue, tx, 1-ty, cp.alpha)
	case ColorPartHue:
		if cp.hueRect.Size.Width <= 0 {
			return
		}
		tx := clampf((float32(local.X)-float32(cp.hueRect.Origin.X))/float32(cp.hueRect.Size.Width), 0, 1)
		cp.SetHSV(tx*360, cp.sat, cp.val, cp.alpha)
	case ColorPartAlpha:
		if !cp.ShowAlpha || cp.alphaRect.Size.Width <= 0 {
			return
		}
		tx := clampf((float32(local.X)-float32(cp.alphaRect.Origin.X))/float32(cp.alphaRect.Size.Width), 0, 1)
		cp.SetHSV(cp.hue, cp.sat, cp.val, tx)
	}
}

func (cp *ColorPicker) cancelDrag() {
	cp.dragging = false
}

func (cp *ColorPicker) commitHexEdit() bool {
	if !cp.editingHex {
		return false
	}
	buf := cp.hexBuf
	cp.editingHex = false
	cp.hexBuf = ""
	return cp.SetHex(buf)
}

func (cp *ColorPicker) cancelHexEdit() {
	cp.editingHex = false
	cp.hexBuf = ""
}

func (cp *ColorPicker) cyclePart(dir int) {
	parts := []ColorPickerPart{ColorPartSV, ColorPartHue}
	if cp.ShowAlpha {
		parts = append(parts, ColorPartAlpha)
	}
	if cp.IsShowHex() {
		parts = append(parts, ColorPartHex)
	}
	if len(cp.Presets) > 0 {
		parts = append(parts, ColorPartPresets)
	}
	idx := 0
	for i, p := range parts {
		if p == cp.activePart {
			idx = i
			break
		}
	}
	next := (idx + dir + len(parts)) % len(parts)
	cp.SetActivePart(parts[next])
}

func (cp *ColorPicker) adjustActive(dx, dy float32, fine bool) bool {
	if cp.Disabled || cp.Hidden {
		return false
	}
	cp.syncFromColor()
	step := float32(0.05)
	hueStep := float32(10)
	if fine {
		step = 0.01
		hueStep = 1
	}
	switch cp.activePart {
	case ColorPartSV:
		return cp.SetHSV(cp.hue, cp.sat+float32(dx*step), cp.val-float32(dy*step), cp.alpha) || (dx != 0 || dy != 0)
	case ColorPartHue:
		if dx != 0 {
			return cp.SetHSV(cp.hue+float32(dx*hueStep), cp.sat, cp.val, cp.alpha) || true
		}
		if dy < 0 {
			cp.SetActivePart(ColorPartSV)
			return true
		}
		if dy > 0 {
			if cp.ShowAlpha {
				cp.SetActivePart(ColorPartAlpha)
				return true
			}
			if cp.IsShowHex() {
				cp.SetActivePart(ColorPartHex)
				return true
			}
			if len(cp.Presets) > 0 {
				cp.SetActivePart(ColorPartPresets)
				return true
			}
		}
		return false
	case ColorPartAlpha:
		if !cp.ShowAlpha {
			cp.SetActivePart(ColorPartSV)
			return false
		}
		if dx != 0 {
			return cp.SetHSV(cp.hue, cp.sat, cp.val, cp.alpha+float32(dx*step)) || true
		}
		if dy < 0 {
			cp.SetActivePart(ColorPartHue)
			return true
		}
		if dy > 0 {
			if cp.IsShowHex() {
				cp.SetActivePart(ColorPartHex)
				return true
			}
			if len(cp.Presets) > 0 {
				cp.SetActivePart(ColorPartPresets)
				return true
			}
		}
		return false
	case ColorPartHex:
		if !cp.IsShowHex() {
			cp.SetActivePart(ColorPartSV)
			return false
		}
		if dy < 0 {
			if cp.ShowAlpha {
				cp.SetActivePart(ColorPartAlpha)
			} else {
				cp.SetActivePart(ColorPartHue)
			}
			return true
		}
		if dy > 0 && len(cp.Presets) > 0 {
			cp.SetActivePart(ColorPartPresets)
			return true
		}
		return false
	case ColorPartPresets:
		if len(cp.Presets) == 0 {
			cp.SetActivePart(ColorPartSV)
			return false
		}
		if dx != 0 {
			stepIdx := 1
			if dx < 0 {
				stepIdx = -1
			}
			cp.presetCursor = (cp.presetCursor + stepIdx + len(cp.Presets)) % len(cp.Presets)
			cp.SetColor(cp.Presets[cp.presetCursor])
			return true
		}
		if dy < 0 {
			if cp.IsShowHex() {
				cp.SetActivePart(ColorPartHex)
			} else if cp.ShowAlpha {
				cp.SetActivePart(ColorPartAlpha)
			} else {
				cp.SetActivePart(ColorPartHue)
			}
			return true
		}
		return false
	default:
		cp.SetActivePart(ColorPartSV)
		return cp.SetHSV(cp.hue, cp.sat+float32(dx*step), cp.val-float32(dy*step), cp.alpha)
	}
}

func (cp *ColorPicker) handleKeyDown(ev core.KeyEvent) bool {
	if cp.Disabled || cp.Hidden {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(ev.Key))
	if ev.Key == " " {
		key = "space"
	}
	if cp.editingHex {
		if key == "tab" {
			return false
		}
		switch key {
		case "enter", "return":
			cp.commitHexEdit()
			return true
		case "escape", "esc":
			cp.cancelHexEdit()
			return true
		case "backspace":
			if len(cp.hexBuf) > 0 {
				cp.hexBuf = cp.hexBuf[:len(cp.hexBuf)-1]
			}
			return true
		}
		typed := ev.Key
		if latin := keyname.Latin(ev); len(typed) > 1 && len(latin) == 1 {
			typed = latin
		}
		if !ev.Modifiers.Control && !ev.Modifiers.Platform && !ev.Modifiers.Alt && len(typed) == 1 {
			ch := typed[0]
			if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') || (ch == '#' && len(cp.hexBuf) == 0) {
				maxLen := 7
				if cp.ShowAlpha {
					maxLen = 9
				}
				if len(cp.hexBuf) < maxLen {
					cp.hexBuf += typed
				}
				return true
			}
		}
		return true
	}

	fine := ev.Modifiers.Shift
	switch key {
	case "left", "arrowleft":
		return cp.adjustActive(-1, 0, fine)
	case "right", "arrowright":
		return cp.adjustActive(1, 0, fine)
	case "up", "arrowup":
		return cp.adjustActive(0, -1, fine)
	case "down", "arrowdown":
		return cp.adjustActive(0, 1, fine)
	case "enter", "return", "space", " ":
		if cp.activePart == ColorPartHex && cp.IsShowHex() {
			cp.editingHex = true
			cp.hexBuf = cp.Hex()
			return true
		}
		cp.cyclePart(1)
		return true
	case "escape", "esc":
		if cp.dragging {
			cp.cancelDrag()
			return true
		}
		return false
	}
	return false
}

func (cp *ColorPicker) effectivePadding(th *Theme) (l, r, t, b float32) {
	if cp.Padding != (core.Edges{}) {
		return nonNegFinite32(float32(cp.Padding.Left)),
			nonNegFinite32(float32(cp.Padding.Right)),
			nonNegFinite32(float32(cp.Padding.Top)),
			nonNegFinite32(float32(cp.Padding.Bottom))
	}
	p := float32(10)
	if th != nil && th.Padding > 0 {
		p = clampf(th.Padding*0.8, 6, 14)
	}
	return p, p, p, p
}

func (cp *ColorPicker) measure(theme *Theme) core.Size {
	th := resolveTheme(theme)
	font := resolveFont(cp.Font, th.styleFont(StyleTypeTextField, ""), th.TextScale)
	padL, padR, padT, padB := cp.effectivePadding(&th)
	svH := float32(132)
	barH := float32(16)
	gap := float32(8)
	prefH := padT + svH + gap + barH + padB
	if cp.ShowAlpha {
		prefH += gap + barH
	}
	if cp.IsShowHex() {
		prefH += gap + max(float32(font.Size)+10, 24)
	}
	if len(cp.Presets) > 0 {
		prefH += gap + 20
	}
	return applySizeConstraints(220+padL+padR, prefH, cp.spec())
}

func (cp *ColorPicker) layout(bounds core.Bounds, theme *Theme) {
	cp.bounds = bounds
	cp.syncFromColor()
	th := resolveTheme(theme)
	font := resolveFont(cp.Font, th.styleFont(StyleTypeTextField, ""), th.TextScale)
	bx, by, bw, bh := sanitizeBounds(bounds)
	padL, padR, padT, padB := cp.effectivePadding(&th)
	ix := bx + padL
	iy := by + padT
	iw := max(0, bw-padL-padR)
	ih := max(0, bh-padT-padB)

	cp.svRect = core.Bounds{}
	cp.hueRect = core.Bounds{}
	cp.alphaRect = core.Bounds{}
	cp.previewRect = core.Bounds{}
	cp.hexRect = core.Bounds{}
	cp.presetRects = cp.presetRects[:0]

	if iw <= 0 || ih <= 0 {
		return
	}

	gap := float32(8)
	barH := min(float32(16), max(8, ih*0.09))
	hexH := float32(0)
	if cp.IsShowHex() {
		hexH = max(float32(font.Size)+10, 24)
	}
	presetH := float32(0)
	if len(cp.Presets) > 0 {
		presetH = 20
	}
	extraH := gap + barH
	if cp.ShowAlpha {
		extraH += gap + barH
	}
	if hexH > 0 {
		extraH += gap + hexH
	}
	if presetH > 0 {
		extraH += gap + presetH
	}
	svH := ih - extraH
	if svH < 24 {
		// Scale down auxiliary bands proportionally so controls never overflow cp.bounds.
		minSV := min(float32(24), ih*0.4)
		rem := max(0, ih-minSV)
		if extraH > 0 {
			scale := min(float32(1), rem/extraH)
			gap *= scale
			barH *= scale
			hexH *= scale
			presetH *= scale
			extraH *= scale
		}
		svH = max(0, ih-extraH)
	}
	if svH > ih {
		svH = ih
	}

	curY := iy
	cp.svRect = core.Bounds{
		Origin: core.Point{X: core.Points(ix), Y: core.Points(curY)},
		Size:   core.Size{Width: core.Points(iw), Height: core.Points(svH)},
	}
	curY += svH + gap

	cp.hueRect = core.Bounds{
		Origin: core.Point{X: core.Points(ix), Y: core.Points(curY)},
		Size:   core.Size{Width: core.Points(iw), Height: core.Points(barH)},
	}
	curY += barH + gap

	if cp.ShowAlpha {
		cp.alphaRect = core.Bounds{
			Origin: core.Point{X: core.Points(ix), Y: core.Points(curY)},
			Size:   core.Size{Width: core.Points(iw), Height: core.Points(barH)},
		}
		curY += barH + gap
	}

	if hexH > 0 {
		prevW := min(hexH*1.3, iw*0.3)
		cp.previewRect = core.Bounds{
			Origin: core.Point{X: core.Points(ix), Y: core.Points(curY)},
			Size:   core.Size{Width: core.Points(prevW), Height: core.Points(hexH)},
		}
		hx := ix + prevW + 6
		hw := max(0, iw-prevW-6)
		cp.hexRect = core.Bounds{
			Origin: core.Point{X: core.Points(hx), Y: core.Points(curY)},
			Size:   core.Size{Width: core.Points(hw), Height: core.Points(hexH)},
		}
		curY += hexH + gap
	}

	if presetH > 0 {
		n := len(cp.Presets)
		pGap := float32(4)
		sw := min(presetH, max(8, (iw-float32(pGap*float32(max(0, n-1))))/float32(n)))
		for i := range n {
			px := ix + float32(float32(i)*(sw+pGap))
			if px+sw > ix+iw+0.5 {
				break
			}
			cp.presetRects = append(cp.presetRects, core.Bounds{
				Origin: core.Point{X: core.Points(px), Y: core.Points(curY)},
				Size:   core.Size{Width: core.Points(sw), Height: core.Points(presetH)},
			})
		}
	}
}

func drawCheckerboard(d *core.Drawing, b core.Bounds, cell float32) {
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 || cell <= 0 {
		return
	}
	x0, y0 := float32(b.Origin.X), float32(b.Origin.Y)
	light := core.RGB(0xcbd5e1)
	dark := core.RGB(0x64748b)
	d.SetFillColor(light).FillRect(x0, y0, w, h)
	d.SetFillColor(dark)
	for row := 0; float32(row)*cell < h; row++ {
		cy := y0 + float32(float32(row)*cell)
		ch := min(cell, y0+h-cy)
		for col := 0; float32(col)*cell < w; col++ {
			if (row+col)%2 == 1 {
				cx := x0 + float32(float32(col)*cell)
				cw := min(cell, x0+w-cx)
				d.FillRect(cx, cy, cw, ch)
			}
		}
	}
}

func (cp *ColorPicker) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	th := resolveTheme(theme)
	theme = &th
	cp.syncFromColor()
	b := cp.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(b.Origin.X), float32(b.Origin.Y)
	radius := resolveRadius(cp.CornerRadius, theme.CornerRadius)

	if cp.Backdrop.Active() {
		drawBackdropSurface(d, theme, b, UniformCorners(radius), cp.Backdrop, 1)
	}
	if !drawCustomFrame(d, b, state, cp.DrawBackground, cp.FrameDrawer, cp.NineSlice, nil, nil) {
		var box *StyleBox
		if cp.Background == 0 && !cp.Backdrop.Active() {
			box = theme.widgetStyle(StyleTypePanel, cp.Variation, state).box
		}
		if !drawStyledFrame(d, b, state, theme, box, theme.PanelFrame, theme.FrameDrawer) {
			bg := cp.Background
			if bg == 0 {
				bg = theme.PanelBackground
			}
			border := cp.Border
			if border == 0 {
				border = theme.PanelBorder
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

	d.Save()
	d.ClipPath(rectPath(x, y, w, h, radius), core.NonZero)
	defer d.Restore()

	// 1. Saturation-Value 2D square.
	if cp.svRect.Size.Width > 0 && cp.svRect.Size.Height > 0 {
		svX, svY := float32(cp.svRect.Origin.X), float32(cp.svRect.Origin.Y)
		svW, svH := float32(cp.svRect.Size.Width), float32(cp.svRect.Size.Height)
		const steps = 12
		cw := svW / steps
		ch := svH / steps
		for iy := range steps {
			vv := 1 - (float32(iy)+0.5)/steps
			for ix := range steps {
				ss := (float32(ix) + 0.5) / steps
				d.SetFillColor(hsvToColor(cp.hue, ss, vv, 1)).FillRect(svX+float32(float32(ix)*cw), svY+float32(float32(iy)*ch), cw+0.5, ch+0.5)
			}
		}
		svBorder := theme.Border
		if state.Focused && cp.activePart == ColorPartSV {
			svBorder = theme.FocusedBorder
		}
		d.SetStrokeColor(svBorder).SetLineWidth(1).StrokePath(rectPath(svX, svY, svW, svH, 0))
		kx := svX + float32(cp.sat*svW)
		ky := svY + float32((1-cp.val)*svH)
		ring := new(core.Path).Arc(kx, ky, 5, 0, 2*math.Pi, false)
		d.SetStrokeColor(core.RGB(0x000000)).SetLineWidth(2.5).StrokePath(ring)
		d.SetStrokeColor(core.RGB(0xffffff)).SetLineWidth(1.5).StrokePath(ring)
	}

	// 2. Hue rainbow bar.
	if cp.hueRect.Size.Width > 0 && cp.hueRect.Size.Height > 0 {
		hx, hy := float32(cp.hueRect.Origin.X), float32(cp.hueRect.Origin.Y)
		hw, hh := float32(cp.hueRect.Size.Width), float32(cp.hueRect.Size.Height)
		const hSteps = 24
		sw := hw / hSteps
		for i := range hSteps {
			hue := (float32(i) + 0.5) / hSteps * 360
			d.SetFillColor(hsvToColor(hue, 1, 1, 1)).FillRect(hx+float32(float32(i)*sw), hy, sw+0.5, hh)
		}
		hBorder := theme.Border
		if state.Focused && cp.activePart == ColorPartHue {
			hBorder = theme.FocusedBorder
		}
		d.SetStrokeColor(hBorder).SetLineWidth(1).StrokePath(rectPath(hx, hy, hw, hh, 0))
		thumbX := hx + float32(clampf(cp.hue/360, 0, 1)*hw)
		d.SetFillColor(core.RGB(0xffffff)).FillRect(thumbX-2, hy-1, 4, hh+2)
		d.SetStrokeColor(core.RGB(0x000000)).SetLineWidth(1).StrokePath(rectPath(thumbX-2, hy-1, 4, hh+2, 0))
	}

	// 3. Optional alpha bar.
	if cp.ShowAlpha && cp.alphaRect.Size.Width > 0 && cp.alphaRect.Size.Height > 0 {
		ax, ay := float32(cp.alphaRect.Origin.X), float32(cp.alphaRect.Origin.Y)
		aw, ah := float32(cp.alphaRect.Size.Width), float32(cp.alphaRect.Size.Height)
		drawCheckerboard(d, cp.alphaRect, 4)
		const aSteps = 16
		sw := float32(aw / aSteps)
		for i := range aSteps {
			aa := (float32(i) + 0.5) / aSteps
			d.SetFillColor(hsvToColor(cp.hue, cp.sat, cp.val, aa)).FillRect(ax+float32(float32(i)*sw), ay, sw+0.5, ah)
		}
		aBorder := theme.Border
		if state.Focused && cp.activePart == ColorPartAlpha {
			aBorder = theme.FocusedBorder
		}
		d.SetStrokeColor(aBorder).SetLineWidth(1).StrokePath(rectPath(ax, ay, aw, ah, 0))
		thumbX := ax + float32(clampf(cp.alpha, 0, 1)*aw)
		d.SetFillColor(core.RGB(0xffffff)).FillRect(thumbX-2, ay-1, 4, ah+2)
		d.SetStrokeColor(core.RGB(0x000000)).SetLineWidth(1).StrokePath(rectPath(thumbX-2, ay-1, 4, ah+2, 0))
	}

	// 4. Preview swatch & Hex box.
	if cp.previewRect.Size.Width > 0 && cp.previewRect.Size.Height > 0 {
		if cp.ShowAlpha {
			drawCheckerboard(d, cp.previewRect, 4)
		}
		px, py := float32(cp.previewRect.Origin.X), float32(cp.previewRect.Origin.Y)
		pw, ph := float32(cp.previewRect.Size.Width), float32(cp.previewRect.Size.Height)
		d.SetFillColor(cp.Color).FillPath(rectPath(px, py, pw, ph, 3), core.NonZero)
		d.SetStrokeColor(theme.Border).SetLineWidth(1).StrokePath(rectPath(px, py, pw, ph, 3))
	}
	if cp.IsShowHex() && cp.hexRect.Size.Width > 0 && cp.hexRect.Size.Height > 0 {
		hx, hy := float32(cp.hexRect.Origin.X), float32(cp.hexRect.Origin.Y)
		hw, hh := float32(cp.hexRect.Size.Width), float32(cp.hexRect.Size.Height)
		hexStyle := theme.widgetStyle(StyleTypeTextField, "", state)
		if hexStyle.box != nil {
			hexStyle.box.drawWithState(d, cp.hexRect, state, theme)
		} else {
			d.SetFillColor(theme.Track).FillPath(rectPath(hx, hy, hw, hh, 3), core.NonZero)
			bCol := theme.Border
			if cp.editingHex {
				bCol = theme.Accent
			}
			d.SetStrokeColor(bCol).SetLineWidth(1).StrokePath(rectPath(hx, hy, hw, hh, 3))
		}
		font := resolveFont(cp.Font, theme.styleFont(StyleTypeTextField, ""), theme.TextScale)
		tc := theme.Text
		if state.Disabled {
			tc = theme.DisabledText
		} else if cp.TextColor != 0 {
			tc = cp.TextColor
		}
		txt := cp.Hex()
		if cp.editingHex {
			txt = cp.hexBuf + "|"
		}
		drawText(d, cp.TextDrawer, theme, TextDrawParams{
			Text:     txt,
			X:        hx + 6,
			Y:        hy + float32(hh/2),
			Font:     font,
			Color:    tc,
			Effects:  resolveTextEffects(cp.Effects, theme.TextEffects),
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			MaxWidth: max(0, hw-12),
			Bounds:   cp.hexRect,
		})
	}

	// 5. Preset swatches.
	for i, pr := range cp.presetRects {
		if i >= len(cp.Presets) {
			break
		}
		px, py := float32(pr.Origin.X), float32(pr.Origin.Y)
		pw, ph := float32(pr.Size.Width), float32(pr.Size.Height)
		if cp.ShowAlpha {
			drawCheckerboard(d, pr, 4)
		}
		d.SetFillColor(cp.Presets[i]).FillPath(rectPath(px, py, pw, ph, 3), core.NonZero)
		bCol := theme.Border
		if state.Focused && cp.activePart == ColorPartPresets && cp.presetCursor == i {
			bCol = theme.FocusedBorder
		} else if cp.Presets[i] == cp.Color {
			bCol = theme.Accent
		}
		d.SetStrokeColor(bCol).SetLineWidth(1.5).StrokePath(rectPath(px, py, pw, ph, 3))
	}

	if state.Focused && !state.Disabled {
		drawFocusRing(d, b, radius, theme)
	}
}

// ColorButton is a focusable swatch button trigger that displays Color and toggles an attached popup ColorPicker.
type ColorButton struct {
	Color     core.Color
	Text      string
	ShowAlpha bool
	ShowHex   bool
	Presets   []core.Color
	OnClick   func()
	OnChange  func(color core.Color)
	Disabled  bool
	// Variation names a Theme.Styles entry (extending StyleTypeButton) that styles this button.
	Variation      string
	Font           core.Font
	Effects        text.TextEffects
	TextColor      core.Color
	Background     core.Color
	Border         core.Color
	CornerRadius   float32
	Padding        core.Edges
	FocusOrder     int
	TouchHitSize   float32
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

	bounds       core.Bounds
	swatchBounds core.Bounds
	open         bool
	colorSet     bool
	picker       *ColorPicker
	attachedRoot *Root
}

// NewColorButton returns a ColorButton initialized with initial color.
func NewColorButton(initial core.Color) *ColorButton {
	if initial == 0 {
		initial = core.RGB(0xffffff)
	}
	return &ColorButton{Color: initial, colorSet: true}
}

// Bounds returns the color button's laid-out rectangle.
func (cb *ColorButton) Bounds() core.Bounds { return cb.bounds }

// SwatchBounds returns the laid-out rectangle of the button's color swatch.
func (cb *ColorButton) SwatchBounds() core.Bounds { return cb.swatchBounds }

// HitBounds returns the color button's interactive hit area, expanded to TouchHitSize when larger than Bounds.
func (cb *ColorButton) HitBounds() core.Bounds            { return expandedHitBounds(cb.bounds, cb.TouchHitSize) }
func (cb *ColorButton) widgetTransform() *Transform       { return &cb.Transform }
func (cb *ColorButton) widgetBackdrop() *BackdropEffect   { return cb.Backdrop }
func (cb *ColorButton) contextMenuFunc() func(core.Point) { return cb.OnContextMenu }
func (cb *ColorButton) focusOrder() int                   { return cb.FocusOrder }
func (cb *ColorButton) hitTestPoint(p core.Point) bool    { return cb.HitBounds().Contains(p) }
func (cb *ColorButton) attachMenuRoot(r *Root)            { cb.attachedRoot = r }

func (cb *ColorButton) spec() layoutSpec {
	return layoutSpec{
		Width:     cb.Width,
		Height:    cb.Height,
		MinWidth:  cb.MinWidth,
		MinHeight: cb.MinHeight,
		Flex:      cb.Flex,
		Align:     cb.Align,
		Hidden:    cb.Hidden,
	}
}

func (cb *ColorButton) focusable() bool         { return !cb.Disabled && !cb.Hidden }
func (cb *ColorButton) childWidgets() []Widget  { return nil }
func (cb *ColorButton) setBounds(r core.Bounds) { cb.bounds = r }

// IsOpen reports whether cb's popup ColorPicker is currently open.
func (cb *ColorButton) IsOpen() bool { return cb != nil && cb.open }

// Picker returns cb's popup ColorPicker, initializing and synchronizing it on demand.
func (cb *ColorButton) Picker() *ColorPicker {
	if cb == nil {
		return nil
	}
	if cb.picker == nil {
		cb.picker = NewColorPicker(cb.effectiveColor())
	}
	cb.syncPicker()
	return cb.picker
}

func (cb *ColorButton) effectiveColor() core.Color {
	c := cb.Color
	if !cb.colorSet && c == 0 {
		c = core.RGB(0xffffff)
	}
	if !cb.ShowAlpha {
		c = c | 0xff
	}
	return c
}

func (cb *ColorButton) syncPicker() {
	if cb.picker == nil {
		return
	}
	cb.picker.ShowAlpha = cb.ShowAlpha
	cb.picker.ShowHex = Bool(true)
	cb.picker.Presets = cb.Presets
	cb.picker.Disabled = cb.Disabled
	eff := cb.effectiveColor()
	cb.picker.Color = eff
	if cb.colorSet && cb.ShowAlpha && eff == 0 {
		cb.picker.hasSynced = true
	}
	cb.picker.syncFromColor()
	cb.picker.OnChange = func(c core.Color) {
		cb.Color = c
		cb.colorSet = true
		if cb.OnChange != nil {
			cb.OnChange(c)
		}
	}
}

// SetColor updates cb.Color, synchronizes its popup ColorPicker, and invokes OnChange on change.
func (cb *ColorButton) SetColor(c core.Color) bool {
	if cb == nil {
		return false
	}
	if !cb.ShowAlpha {
		c = c | 0xff
	}
	prev := cb.effectiveColor()
	wasSet := cb.colorSet || cb.Color != 0
	cb.Color = c
	cb.colorSet = true
	if cb.picker != nil {
		cb.picker.ShowAlpha = cb.ShowAlpha
		cb.picker.Color = c
		if cb.ShowAlpha && c == 0 {
			cb.picker.hasSynced = true
		}
		cb.picker.syncFromColor()
	}
	if wasSet && prev == c {
		return false
	}
	if cb.OnChange != nil {
		cb.OnChange(c)
	}
	return true
}

// Open opens cb's popup ColorPicker overlay (and attaches it to Root if mounted).
func (cb *ColorButton) Open() bool {
	if cb == nil || cb.Disabled || cb.Hidden {
		return false
	}
	p := cb.Picker()
	p.cancelDrag()
	p.cancelHexEdit()
	cb.open = true
	if cb.attachedRoot != nil {
		cb.attachedRoot.openColorPopup(cb)
	}
	return true
}

// Close closes cb's popup ColorPicker overlay and cancels any active drag.
func (cb *ColorButton) Close() {
	if cb == nil {
		return
	}
	if cb.picker != nil {
		cb.picker.cancelDrag()
		cb.picker.cancelHexEdit()
	}
	wasOpen := cb.open
	cb.open = false
	if wasOpen && cb.attachedRoot != nil && cb.attachedRoot.colorPopup == cb {
		cb.attachedRoot.closeColorPopup()
	}
}

func (cb *ColorButton) toggleOpen() bool {
	if cb == nil || cb.Disabled || cb.Hidden {
		return false
	}
	if cb.OnClick != nil {
		cb.OnClick()
	}
	if cb.open {
		cb.Close()
		return true
	}
	return cb.Open()
}

func (cb *ColorButton) displayLabel() string {
	if cb.Text != "" {
		return cb.Text
	}
	if cb.ShowHex {
		return formatColorHex(cb.effectiveColor(), cb.ShowAlpha)
	}
	return ""
}

func (cb *ColorButton) measure(theme *Theme) core.Size {
	th := resolveTheme(theme)
	font := resolveFont(cb.Font, th.styleFont(StyleTypeButton, cb.Variation), th.TextScale)
	padX := float32(cb.Padding.Left + cb.Padding.Right)
	padY := float32(cb.Padding.Top + cb.Padding.Bottom)
	if cb.Padding == (core.Edges{}) {
		p := max(th.Padding*0.5, 6)
		padX = 2 * p
		padY = p
	}
	swatchSize := max(float32(font.Size)*1.15, 18)
	label := cb.displayLabel()
	prefW := padX + swatchSize
	prefH := max(swatchSize+padY*2, 32)
	if label != "" {
		tw, thText := measureText(label, font, &th)
		prefW += 8 + tw
		prefH = max(prefH, thText+padY*2)
	} else {
		prefW = max(prefW, 44)
	}
	return applySizeConstraints(prefW, prefH, cb.spec())
}

func (cb *ColorButton) layout(bounds core.Bounds, theme *Theme) {
	cb.bounds = bounds
	bx, by, bw, bh := sanitizeBounds(bounds)
	if bw <= 0 || bh <= 0 {
		cb.swatchBounds = core.Bounds{}
		return
	}
	padL := float32(cb.Padding.Left)
	padR := float32(cb.Padding.Right)
	padT := float32(cb.Padding.Top)
	padB := float32(cb.Padding.Bottom)
	if cb.Padding == (core.Edges{}) {
		p := float32(6)
		if theme != nil && theme.Padding > 0 {
			p = clampf(theme.Padding*0.5, 4, 8)
		}
		padL, padR, padT, padB = p, p, p, p
	}
	innerW := max(0, bw-padL-padR)
	innerH := max(0, bh-padT-padB)
	if cb.displayLabel() == "" {
		cb.swatchBounds = core.Bounds{
			Origin: core.Point{X: core.Points(bx + padL), Y: core.Points(by + padT)},
			Size:   core.Size{Width: core.Points(innerW), Height: core.Points(innerH)},
		}
		return
	}
	sw := min(innerH, max(12, innerW*0.3))
	cb.swatchBounds = core.Bounds{
		Origin: core.Point{X: core.Points(bx + padL), Y: core.Points(by + float32((bh-sw)/2))},
		Size:   core.Size{Width: core.Points(sw), Height: core.Points(sw)},
	}
}

func (cb *ColorButton) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	th := resolveTheme(theme)
	theme = &th
	rect := cb.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(cb.CornerRadius, theme.CornerRadius)
	styleState := state
	if cb.open && !state.Disabled {
		styleState.Pressed = true
	}
	style := theme.widgetStyle(StyleTypeButton, cb.Variation, styleState)

	if cb.Backdrop.Active() {
		drawBackdropSurface(d, theme, rect, UniformCorners(radius), cb.Backdrop, 1)
	}
	if !drawCustomFrame(d, rect, styleState, cb.DrawBackground, cb.FrameDrawer, cb.NineSlice, nil, nil) {
		var box *StyleBox
		if cb.Background == 0 && !cb.Backdrop.Active() {
			box = style.box
		}
		if !drawStyledFrame(d, rect, styleState, theme, box, theme.ButtonFrame, theme.FrameDrawer) {
			fill := cb.Background
			if fill == 0 {
				fill = theme.Background
			}
			border := cb.Border
			if border == 0 {
				border = theme.Border
			}
			switch {
			case styleState.Disabled:
				fill = theme.Disabled
			case styleState.Pressed:
				fill = theme.Active
				border = theme.Accent
			case styleState.Hovered:
				fill = theme.Hover
			}
			shape := rectPath(x, y, w, h, radius)
			d.SetFillColor(fill).FillPath(shape, core.NonZero)
			if visibleColor(border) && theme.BorderWidth > 0 {
				d.SetStrokeColor(border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
			}
		}
	}

	sw := cb.swatchBounds
	if sw.Size.Width > 0 && sw.Size.Height > 0 {
		sx, sy := float32(sw.Origin.X), float32(sw.Origin.Y)
		sww, swh := float32(sw.Size.Width), float32(sw.Size.Height)
		if cb.ShowAlpha {
			drawCheckerboard(d, sw, 4)
		}
		sr := min(radius*0.6, min(sww, swh)/4)
		d.SetFillColor(cb.effectiveColor()).FillPath(rectPath(sx, sy, sww, swh, sr), core.NonZero)
		d.SetStrokeColor(theme.Border).SetLineWidth(1).StrokePath(rectPath(sx, sy, sww, swh, sr))
	}

	if label := cb.displayLabel(); label != "" {
		font := resolveFont(cb.Font, theme.styleFont(StyleTypeButton, cb.Variation), theme.TextScale)
		tc := theme.Text
		if state.Disabled {
			tc = theme.DisabledText
		} else if style.textColor != 0 {
			tc = style.textColor
		} else if cb.TextColor != 0 {
			tc = cb.TextColor
		}
		tx := float32(sw.Origin.X) + float32(sw.Size.Width) + 8 + float32(style.offset.X)
		drawText(d, cb.TextDrawer, theme, TextDrawParams{
			Text:     label,
			X:        tx,
			Y:        y + float32(h/2) + float32(style.offset.Y),
			Font:     font,
			Color:    tc,
			Effects:  resolveTextEffects(cb.Effects, theme.TextEffects),
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			MaxWidth: max(0, x+w-tx-6),
			Bounds:   rect,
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
