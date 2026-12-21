package gamewidget

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// DefaultLongPressDuration is the touch hold duration that raises OnContextMenu when LongPressDuration is zero.
	DefaultLongPressDuration = 500 * time.Millisecond
	// DefaultLongPressMoveSlop is the maximum touch drift in points before a touch hold cancels long-press detection.
	DefaultLongPressMoveSlop float32 = 12
)

type rootAttachWidget interface {
	attachMenuRoot(r *Root)
}

type contextMenuWidget interface {
	contextMenuFunc() func(core.Point)
}

// Dropdown is a focusable picker that displays the currently selected item and opens a popup menu
// of MenuItem entries (with icons, separators, disabled entries, checkboxes, radios, and submenus).
type Dropdown struct {
	// Label optionally displays a left-aligned field name beside the selected value (useful in options screens).
	Label string
	// Items lists the menu entries shown when the dropdown opens.
	Items []MenuItem
	// Selected is the 0-based index of the currently selected item in Items (-1 for none).
	Selected int
	// Placeholder is shown when Selected is out of range or has no display text.
	Placeholder string
	// OnSelect is invoked with the chosen item's ID when the player picks an entry.
	OnSelect func(id string)
	// Translate optionally resolves MenuItem.TextKey into display text.
	Translate func(key string) string
	// Placement chooses anchored placement (default) or bottom-edge sheet placement (MenuSheetPosition).
	Placement MenuPositionMode
	// SafeArea optionally constrains popup placement inside the layer bounds.
	SafeArea core.Bounds
	// SafeInsets optionally insets the layer bounds when SafeArea is zero.
	SafeInsets core.Edges
	// Layers optionally specifies the Layers stack to open the popup on.
	// When nil, Dropdown automatically uses the Layers stack owning its Root (or a Root-local popup fallback).
	Layers *Layers

	Disabled bool
	// Variation names a Theme.Styles entry that styles this dropdown in place of the theme's button style.
	Variation      string
	Font           core.Font
	Effects        text.TextEffects
	TextColor      core.Color
	Background     core.Color
	CornerRadius   float32
	Padding        core.Edges
	FocusOrder     int
	TouchHitSize   float32
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Nav            NavOverrides
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	TextDrawer     TextDrawer
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds    core.Bounds
	root      *Root
	openLayer *Layer
	openLocal *popupMenu
}

// Bounds returns the dropdown's laid-out rectangle.
func (dd *Dropdown) Bounds() core.Bounds               { return dd.bounds }
func (dd *Dropdown) widgetTransform() *Transform       { return &dd.Transform }
func (dd *Dropdown) attachMenuRoot(r *Root)            { dd.root = r }
func (dd *Dropdown) contextMenuFunc() func(core.Point) { return dd.OnContextMenu }

// HitBounds returns the dropdown's interactive hit area, expanded to TouchHitSize when larger than Bounds.
func (dd *Dropdown) HitBounds() core.Bounds {
	return expandedHitBounds(dd.bounds, dd.TouchHitSize)
}

func (dd *Dropdown) spec() layoutSpec {
	return layoutSpec{
		Width:     dd.Width,
		Height:    dd.Height,
		MinWidth:  dd.MinWidth,
		MinHeight: dd.MinHeight,
		Flex:      dd.Flex,
		Align:     dd.Align,
		Hidden:    dd.Hidden,
	}
}

func (dd *Dropdown) focusable() bool                { return !dd.Disabled && !dd.Hidden }
func (dd *Dropdown) focusOrder() int                { return dd.FocusOrder }
func (dd *Dropdown) hitTestPoint(p core.Point) bool { return dd.HitBounds().Contains(p) }
func (dd *Dropdown) childWidgets() []Widget         { return nil }
func (dd *Dropdown) setBounds(r core.Bounds)        { dd.bounds = r }

// SelectedID returns the ID of the currently selected item, or "" if Selected is out of range.
func (dd *Dropdown) SelectedID() string {
	if dd == nil || dd.Selected < 0 || dd.Selected >= len(dd.Items) {
		return ""
	}
	return dd.Items[dd.Selected].ID
}

// SelectedText returns the display label of the currently selected item, or Placeholder if none.
func (dd *Dropdown) SelectedText() string {
	if dd == nil {
		return ""
	}
	if dd.Selected >= 0 && dd.Selected < len(dd.Items) {
		if text := menuItemText(dd.Items[dd.Selected], dd.Translate); text != "" {
			return text
		}
	}
	return dd.Placeholder
}

// Select sets Selected to index if it is selectable and invokes OnSelect with its ID.
func (dd *Dropdown) Select(index int) bool {
	if dd == nil || dd.Disabled {
		return false
	}
	m := Menu{Items: dd.Items, Translate: dd.Translate}
	if !m.Selectable(index) {
		return false
	}
	dd.Selected = index
	if dd.OnSelect != nil {
		dd.OnSelect(dd.Items[index].ID)
	}
	return true
}

// SelectID finds the first selectable item matching id, updates Selected, and invokes OnSelect.
func (dd *Dropdown) SelectID(id string) bool {
	if dd == nil || dd.Disabled || id == "" {
		return false
	}
	m := Menu{Items: dd.Items, Translate: dd.Translate}
	idx := m.IndexByID(id)
	if idx < 0 {
		return false
	}
	return dd.Select(idx)
}

// IsOpen reports whether the dropdown's popup menu is currently open.
func (dd *Dropdown) IsOpen() bool {
	if dd == nil {
		return false
	}
	if dd.openLayer != nil && !dd.openLayer.Closed() {
		return true
	}
	if dd.openLocal != nil && dd.root != nil && dd.root.popup == dd.openLocal {
		return true
	}
	return false
}

// Close closes the dropdown's popup menu if currently open.
func (dd *Dropdown) Close() bool {
	if dd == nil {
		return false
	}
	if dd.openLayer != nil && !dd.openLayer.Closed() {
		layer := dd.openLayer
		dd.openLayer = nil
		return layer.Close()
	}
	if dd.openLocal != nil && dd.root != nil && dd.root.popup == dd.openLocal {
		dd.openLocal = nil
		dd.root.closeLocalPopup()
		return true
	}
	return false
}

// Open opens the dropdown's popup menu on its Layers stack (or standalone Root) and returns the Layer handle when opened on Layers.
func (dd *Dropdown) Open() *Layer {
	if dd == nil || dd.Disabled || dd.Hidden || len(dd.Items) == 0 {
		return nil
	}
	if dd.IsOpen() {
		return dd.openLayer
	}
	items := slices.Clone(dd.Items)
	if dd.Selected >= 0 && dd.Selected < len(items) && !items[dd.Selected].Separator && items[dd.Selected].Check == CheckNone {
		items[dd.Selected].Checked = true
	}
	menu := Menu{
		Items:     items,
		Translate: dd.Translate,
	}
	anchor := dd.bounds
	if dd.root != nil {
		anchor = dd.root.widgetWindowBounds(dd.bounds)
	}
	var opts MenuOptions
	if dd.Placement == MenuSheetPosition {
		opts = MenuSheet()
	} else {
		opts = MenuAt(anchor)
	}
	opts.SafeArea = dd.SafeArea
	opts.SafeInsets = dd.SafeInsets
	opts.Translate = dd.Translate
	opts.InitialSelected = dd.Selected
	opts.MinWidth = float32(anchor.Size.Width)
	if dd.root != nil && dd.root.Theme != nil {
		opts.Theme = dd.root.Theme
	}
	var openedLayer *Layer
	var openedLocal *popupMenu
	opts.OnClose = func() {
		if openedLayer != nil && dd.openLayer == openedLayer {
			dd.openLayer = nil
		}
		if openedLocal != nil && dd.openLocal == openedLocal {
			dd.openLocal = nil
		}
	}

	onPick := func(id string) {
		m := Menu{Items: dd.Items, Translate: dd.Translate}
		if idx := m.IndexByID(id); idx >= 0 {
			dd.Selected = idx
		}
		if dd.OnSelect != nil {
			dd.OnSelect(id)
		}
	}

	layers := dd.Layers
	if layers == nil && dd.root != nil {
		layers = dd.root.layers
	}
	if layers != nil {
		layer := layers.OpenMenu(menu, opts, onPick)
		openedLayer = layer
		dd.openLayer = layer
		return layer
	}
	if dd.root != nil {
		local := dd.root.openLocalPopup(menu, opts, dd, onPick)
		openedLocal = local
		dd.openLocal = local
	}
	return nil
}

func (dd *Dropdown) toggleOpen() bool {
	if dd.Disabled || dd.Hidden {
		return false
	}
	if dd.IsOpen() {
		return dd.Close()
	}
	if len(dd.Items) == 0 {
		return false
	}
	return dd.Open() != nil || dd.IsOpen()
}

func (dd *Dropdown) measure(theme *Theme) core.Size {
	font := resolveFont(dd.Font, theme.styleFont(StyleTypeButton, dd.Variation), theme.TextScale)
	var maxValW float32
	hasIcon := false
	for _, it := range dd.Items {
		if it.Separator {
			continue
		}
		if hasImageSource(it.Icon) {
			hasIcon = true
		}
		tw, _ := measureText(menuItemText(it, dd.Translate), font, theme)
		if tw > maxValW {
			maxValW = tw
		}
	}
	if dd.Placeholder != "" {
		pw, _ := measureText(dd.Placeholder, font, theme)
		if pw > maxValW {
			maxValW = pw
		}
	}
	_, th := measureText("Ag", font, theme)
	iconSize := float32(0)
	if hasIcon {
		iconSize = max(float32(font.Size)*1.1, 16) + 8
	}
	chevronW := float32(18)

	var padX, padY float32
	if dd.Padding != (core.Edges{}) {
		padX = float32(dd.Padding.Left + dd.Padding.Right)
		padY = float32(dd.Padding.Top + dd.Padding.Bottom)
	} else {
		pad := max(theme.Padding, 4)
		padX = 2 * pad
		padY = pad
	}

	prefW := maxValW + iconSize + chevronW + padX
	if dd.Label != "" {
		lw, _ := measureText(dd.Label, font, theme)
		prefW += lw + max(theme.Padding, 12)
	}
	prefH := max(th+padY, 32)
	return applySizeConstraints(prefW, prefH, dd.spec())
}

func (dd *Dropdown) layout(bounds core.Bounds, _ *Theme) {
	dd.bounds = bounds
}

func (dd *Dropdown) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := dd.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(dd.CornerRadius, theme.CornerRadius)
	styleState := state
	if dd.IsOpen() && !state.Disabled {
		styleState.Pressed = true
	}
	style := theme.widgetStyle(StyleTypeButton, dd.Variation, styleState)

	fill := theme.Background
	if dd.Background != 0 {
		fill = dd.Background
	}
	border := theme.Border
	textColor := theme.Text
	if state.Disabled {
		textColor = theme.DisabledText
	}
	if style.textColor != 0 {
		textColor = style.textColor
	}
	if dd.TextColor != 0 && !state.Disabled {
		textColor = dd.TextColor
	}
	switch {
	case state.Disabled:
		fill = theme.Disabled
	case state.Pressed || dd.IsOpen():
		fill = theme.Active
		border = theme.Accent
	case state.Hovered:
		fill = theme.Hover
	}

	if !drawCustomFrame(d, rect, state, dd.DrawBackground, dd.FrameDrawer, dd.NineSlice, nil, nil) {
		var box *StyleBox
		if dd.Background == 0 {
			box = style.box
		}
		if !drawStyledFrame(d, rect, state, theme, box, theme.ButtonFrame, theme.FrameDrawer) {
			shape := rectPath(x, y, w, h, radius)
			d.SetFillColor(fill).FillPath(shape, core.NonZero)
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

	font := resolveFont(dd.Font, theme.styleFont(StyleTypeButton, dd.Variation), theme.TextScale)
	padL := max(theme.Padding, 10)
	padR := max(theme.Padding, 10)
	if dd.Padding != (core.Edges{}) {
		padL = float32(dd.Padding.Left)
		padR = float32(dd.Padding.Right)
	}
	x += float32(style.offset.X)
	cy := y + float32(h/2) + float32(style.offset.Y)

	// Downward (or upward when open) chevron on the right.
	chevX := x + w - padR - 4
	chevColor := theme.MutedText
	if state.Disabled {
		chevColor = theme.DisabledText
	} else if state.Hovered || state.Focused || dd.IsOpen() {
		chevColor = textColor
	}
	drawDropdownChevron(d, chevX, cy, 4.5, dd.IsOpen(), chevColor)

	var selItem *MenuItem
	if dd.Selected >= 0 && dd.Selected < len(dd.Items) && !dd.Items[dd.Selected].Separator {
		selItem = &dd.Items[dd.Selected]
	}
	valText := dd.SelectedText()
	valColor := textColor
	if (selItem == nil || menuItemText(*selItem, dd.Translate) == "") && !state.Disabled {
		valColor = theme.MutedText
	}

	if dd.Label != "" {
		// Left-aligned field label, right-aligned selected value next to chevron.
		drawText(d, dd.TextDrawer, theme, TextDrawParams{
			Text:     dd.Label,
			X:        x + padL,
			Y:        cy,
			Font:     font,
			Color:    textColor,
			Effects:  resolveTextEffects(dd.Effects, theme.TextEffects),
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			Bounds:   rect,
		})
		valRight := chevX - 12
		if valText != "" {
			drawText(d, dd.TextDrawer, theme, TextDrawParams{
				Text:     valText,
				X:        valRight,
				Y:        cy,
				Font:     font,
				Color:    valColor,
				Effects:  resolveTextEffects(dd.Effects, theme.TextEffects),
				Align:    core.TextAlignEnd,
				Baseline: core.BaselineMiddle,
				Bounds:   rect,
			})
		}
		if selItem != nil && hasImageSource(selItem.Icon) {
			iconSize := min(max(float32(font.Size)*1.1, 16), max(h-8, 12))
			vw, _ := measureText(valText, font, theme)
			ix := valRight - vw - 6 - iconSize
			iy := cy - float32(iconSize/2)
			drawWidgetIcon(d, selItem.Icon, selItem.IconSrc, ix, iy, iconSize, state.Disabled)
		}
		return
	}

	cx := x + padL
	if selItem != nil && hasImageSource(selItem.Icon) {
		iconSize := min(max(float32(font.Size)*1.1, 16), max(h-8, 12))
		drawWidgetIcon(d, selItem.Icon, selItem.IconSrc, cx, cy-float32(iconSize/2), iconSize, state.Disabled)
		cx += iconSize + 8
	}
	if valText != "" {
		drawText(d, dd.TextDrawer, theme, TextDrawParams{
			Text:     valText,
			X:        cx,
			Y:        cy,
			Font:     font,
			Color:    valColor,
			Effects:  resolveTextEffects(dd.Effects, theme.TextEffects),
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			Bounds:   rect,
		})
	}
}

// MenuButton is a focusable button that opens an attached popup Menu when activated.
type MenuButton struct {
	Text       string
	Icon       core.ImageSource
	IconSrc    core.Bounds
	Menu       Menu
	OnSelect   func(id string)
	Placement  MenuPositionMode
	SafeArea   core.Bounds
	SafeInsets core.Edges
	// Layers optionally specifies the Layers stack to open the popup on.
	// When nil, MenuButton automatically uses the Layers stack owning its Root (or a Root-local popup fallback).
	Layers *Layers

	Disabled bool
	// Variation names a Theme.Styles entry that styles this menu button in place of the theme's button style.
	Variation      string
	Font           core.Font
	Effects        text.TextEffects
	TextColor      core.Color
	Background     core.Color
	CornerRadius   float32
	Padding        core.Edges
	FocusOrder     int
	TouchHitSize   float32
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Nav            NavOverrides
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	TextDrawer     TextDrawer
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds    core.Bounds
	root      *Root
	openLayer *Layer
	openLocal *popupMenu
}

// Bounds returns the menu button's laid-out rectangle.
func (mb *MenuButton) Bounds() core.Bounds               { return mb.bounds }
func (mb *MenuButton) widgetTransform() *Transform       { return &mb.Transform }
func (mb *MenuButton) attachMenuRoot(r *Root)            { mb.root = r }
func (mb *MenuButton) contextMenuFunc() func(core.Point) { return mb.OnContextMenu }

// HitBounds returns the menu button's interactive hit area, expanded to TouchHitSize when larger than Bounds.
func (mb *MenuButton) HitBounds() core.Bounds {
	return expandedHitBounds(mb.bounds, mb.TouchHitSize)
}

func (mb *MenuButton) spec() layoutSpec {
	return layoutSpec{
		Width:     mb.Width,
		Height:    mb.Height,
		MinWidth:  mb.MinWidth,
		MinHeight: mb.MinHeight,
		Flex:      mb.Flex,
		Align:     mb.Align,
		Hidden:    mb.Hidden,
	}
}

func (mb *MenuButton) focusable() bool                { return !mb.Disabled && !mb.Hidden }
func (mb *MenuButton) focusOrder() int                { return mb.FocusOrder }
func (mb *MenuButton) hitTestPoint(p core.Point) bool { return mb.HitBounds().Contains(p) }
func (mb *MenuButton) childWidgets() []Widget         { return nil }
func (mb *MenuButton) setBounds(r core.Bounds)        { mb.bounds = r }

// IsOpen reports whether the menu button's popup is currently open.
func (mb *MenuButton) IsOpen() bool {
	if mb == nil {
		return false
	}
	if mb.openLayer != nil && !mb.openLayer.Closed() {
		return true
	}
	if mb.openLocal != nil && mb.root != nil && mb.root.popup == mb.openLocal {
		return true
	}
	return false
}

// Close closes the menu button's popup if currently open.
func (mb *MenuButton) Close() bool {
	if mb == nil {
		return false
	}
	if mb.openLayer != nil && !mb.openLayer.Closed() {
		layer := mb.openLayer
		mb.openLayer = nil
		return layer.Close()
	}
	if mb.openLocal != nil && mb.root != nil && mb.root.popup == mb.openLocal {
		mb.openLocal = nil
		mb.root.closeLocalPopup()
		return true
	}
	return false
}

// Open opens mb.Menu on its Layers stack (or standalone Root) and returns the Layer handle when opened on Layers.
func (mb *MenuButton) Open() *Layer {
	if mb == nil || mb.Disabled || mb.Hidden || len(mb.Menu.Items) == 0 {
		return nil
	}
	if mb.IsOpen() {
		return mb.openLayer
	}
	anchor := mb.bounds
	if mb.root != nil {
		anchor = mb.root.widgetWindowBounds(mb.bounds)
	}
	var opts MenuOptions
	if mb.Placement == MenuSheetPosition {
		opts = MenuSheet()
	} else {
		opts = MenuAt(anchor)
	}
	opts.SafeArea = mb.SafeArea
	opts.SafeInsets = mb.SafeInsets
	opts.Translate = mb.Menu.Translate
	opts.InitialSelected = -1
	opts.MinWidth = float32(anchor.Size.Width)
	if mb.root != nil && mb.root.Theme != nil {
		opts.Theme = mb.root.Theme
	}
	var openedLayer *Layer
	var openedLocal *popupMenu
	opts.OnClose = func() {
		if openedLayer != nil && mb.openLayer == openedLayer {
			mb.openLayer = nil
		}
		if openedLocal != nil && mb.openLocal == openedLocal {
			mb.openLocal = nil
		}
	}

	layers := mb.Layers
	if layers == nil && mb.root != nil {
		layers = mb.root.layers
	}
	if layers != nil {
		layer := layers.OpenMenu(mb.Menu, opts, mb.OnSelect)
		openedLayer = layer
		mb.openLayer = layer
		return layer
	}
	if mb.root != nil {
		local := mb.root.openLocalPopup(mb.Menu, opts, mb, mb.OnSelect)
		openedLocal = local
		mb.openLocal = local
	}
	return nil
}

func (mb *MenuButton) toggleOpen() bool {
	if mb.Disabled || mb.Hidden {
		return false
	}
	if mb.IsOpen() {
		return mb.Close()
	}
	if len(mb.Menu.Items) == 0 {
		return false
	}
	return mb.Open() != nil || mb.IsOpen()
}

func (mb *MenuButton) measure(theme *Theme) core.Size {
	font := resolveFont(mb.Font, theme.styleFont(StyleTypeButton, mb.Variation), theme.TextScale)
	tw, th := measureText(mb.Text, font, theme)
	var iconW float32
	if hasImageSource(mb.Icon) {
		iconW = max(float32(font.Size)*1.1, 16)
		if mb.Text != "" {
			iconW += 8
		}
	}
	chevronW := float32(16)
	var padX, padY float32
	if mb.Padding != (core.Edges{}) {
		padX = float32(mb.Padding.Left + mb.Padding.Right)
		padY = float32(mb.Padding.Top + mb.Padding.Bottom)
	} else {
		pad := max(theme.Padding, 4)
		padX = 2 * pad
		padY = pad
	}
	prefW := tw + iconW + chevronW + padX
	prefH := max(th+padY, 32)
	return applySizeConstraints(prefW, prefH, mb.spec())
}

func (mb *MenuButton) layout(bounds core.Bounds, _ *Theme) {
	mb.bounds = bounds
}

func (mb *MenuButton) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := mb.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(mb.CornerRadius, theme.CornerRadius)
	styleState := state
	if mb.IsOpen() && !state.Disabled {
		styleState.Pressed = true
	}
	style := theme.widgetStyle(StyleTypeButton, mb.Variation, styleState)

	fill := theme.Background
	if mb.Background != 0 {
		fill = mb.Background
	}
	border := theme.Border
	textColor := theme.Text
	if state.Disabled {
		textColor = theme.DisabledText
	}
	if style.textColor != 0 {
		textColor = style.textColor
	}
	if mb.TextColor != 0 && !state.Disabled {
		textColor = mb.TextColor
	}
	switch {
	case state.Disabled:
		fill = theme.Disabled
	case state.Pressed || mb.IsOpen():
		fill = theme.Active
		border = theme.Accent
	case state.Hovered:
		fill = theme.Hover
	}

	if !drawCustomFrame(d, rect, state, mb.DrawBackground, mb.FrameDrawer, mb.NineSlice, nil, nil) {
		var box *StyleBox
		if mb.Background == 0 {
			box = style.box
		}
		if !drawStyledFrame(d, rect, state, theme, box, theme.ButtonFrame, theme.FrameDrawer) {
			shape := rectPath(x, y, w, h, radius)
			d.SetFillColor(fill).FillPath(shape, core.NonZero)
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

	font := resolveFont(mb.Font, theme.styleFont(StyleTypeButton, mb.Variation), theme.TextScale)
	padL := max(theme.Padding, 10)
	padR := max(theme.Padding, 10)
	if mb.Padding != (core.Edges{}) {
		padL = float32(mb.Padding.Left)
		padR = float32(mb.Padding.Right)
	}
	x += float32(style.offset.X)
	cy := y + float32(h/2) + float32(style.offset.Y)

	chevX := x + w - padR - 4
	chevColor := theme.MutedText
	if state.Disabled {
		chevColor = theme.DisabledText
	} else if state.Hovered || state.Focused || mb.IsOpen() {
		chevColor = textColor
	}
	drawDropdownChevron(d, chevX, cy, 4.5, mb.IsOpen(), chevColor)

	cx := x + padL
	if hasImageSource(mb.Icon) {
		iconSize := min(max(float32(font.Size)*1.1, 16), max(h-8, 12))
		drawWidgetIcon(d, mb.Icon, mb.IconSrc, cx, cy-float32(iconSize/2), iconSize, state.Disabled)
		cx += iconSize + 8
	}
	if mb.Text != "" {
		drawText(d, mb.TextDrawer, theme, TextDrawParams{
			Text:     mb.Text,
			X:        cx,
			Y:        cy,
			Font:     font,
			Color:    textColor,
			Effects:  resolveTextEffects(mb.Effects, theme.TextEffects),
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			Bounds:   rect,
		})
	}
}

func drawDropdownChevron(d *core.Drawing, cx, cy, half float32, pointUp bool, col core.Color) {
	p := new(core.Path)
	if pointUp {
		p.MoveTo(cx-half, cy+float32(half*0.4)).
			LineTo(cx, cy-float32(half*0.5)).
			LineTo(cx+half, cy+float32(half*0.4))
	} else {
		p.MoveTo(cx-half, cy-float32(half*0.4)).
			LineTo(cx, cy+float32(half*0.5)).
			LineTo(cx+half, cy-float32(half*0.4))
	}
	d.SetStrokeColor(col).
		SetLineWidth(1.8).
		SetLineCap(core.CapRound).
		SetLineJoin(core.JoinRound).
		StrokePath(p)
}

func drawWidgetIcon(d *core.Drawing, img core.ImageSource, src core.Bounds, x, y, size float32, disabled bool) {
	d.Save()
	if disabled {
		d.SetAlpha(0.45)
	}
	if src.Size.Width > 0 && src.Size.Height > 0 {
		d.DrawImageFrom(
			img,
			float32(src.Origin.X), float32(src.Origin.Y),
			float32(src.Size.Width), float32(src.Size.Height),
			x, y, size, size,
		)
	} else {
		d.DrawImageIn(img, x, y, size, size)
	}
	d.Restore()
}

// hitContextMenu walks visible widgets deepest-first (including non-focusable widgets) and invokes
// the first widget with a context menu callback (either via OnContextMenu field or Root.SetContextMenu).
func (r *Root) findContextMenuHandler(w Widget, p core.Point) func(core.Point) {
	if w == nil || w.spec().Hidden {
		return nil
	}
	local := p
	if tr := WidgetTransform(w); tr != nil && tr.HasSpatialTransform() {
		inv, ok := tr.InvertPoint(w.Bounds(), p)
		if !ok {
			return nil
		}
		local = inv
	}
	children := w.childWidgets()
	skipChildren := false
	if cl, ok := w.(childClipper); ok {
		if cb, cr, want := cl.childClipBounds(); want && !pointInClipBounds(cb, cr, local) {
			skipChildren = true
		}
	}
	if !skipChildren {
		for i := len(children) - 1; i >= 0; i-- {
			if fn := r.findContextMenuHandler(children[i], local); fn != nil {
				return fn
			}
		}
	}
	if rawPointerFilter(w) == PointerIgnore {
		return nil
	}
	hit := false
	if ht, ok := w.(customHitTestWidget); ok {
		hit = ht.hitTestPoint(local)
	} else {
		b := w.Bounds()
		hit = b.Size.Width > 0 && b.Size.Height > 0 && b.Contains(local)
	}
	if !hit {
		return nil
	}
	return r.contextMenuCallbackFor(w)
}

func (r *Root) contextMenuCallbackFor(w Widget) func(core.Point) {
	if w == nil {
		return nil
	}
	if r != nil && r.contextMenus != nil {
		if fn := r.contextMenus[w]; fn != nil {
			return fn
		}
	}
	if cm, ok := w.(contextMenuWidget); ok {
		return cm.contextMenuFunc()
	}
	return nil
}
