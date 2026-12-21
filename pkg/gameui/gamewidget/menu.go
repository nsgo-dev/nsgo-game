package gamewidget

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

// MenuCheck picks the check indicator drawn beside a MenuItem.
type MenuCheck uint8

const (
	// CheckNone draws no checkbox or radio outline (a subtle checkmark is still drawn if Checked is true).
	CheckNone MenuCheck = iota
	// CheckBox draws a square checkbox indicator reflecting MenuItem.Checked.
	CheckBox
	// CheckRadio draws a circular radio indicator reflecting MenuItem.Checked.
	CheckRadio
)

// MenuItem is an actionable, checkable, submenu, or separator row in a dropdown or popup menu.
type MenuItem struct {
	ID        string
	Text      string
	TextKey   string
	Icon      core.ImageSource
	IconSrc   core.Bounds
	Check     MenuCheck
	Disabled  bool
	Separator bool
	Checked   bool
	Submenu   *Menu
}

// Menu is a deterministic ordered popup menu model.
type Menu struct {
	Items []MenuItem
	// Translate optionally resolves MenuItem.TextKey into display text.
	// When nil (or when Translate returns ""), MenuItem.Text is used, falling back to TextKey then ID.
	Translate func(key string) string
}

// DisplayText returns the resolved user-visible label for item index, or "" if out of range.
func (m Menu) DisplayText(index int) string {
	if index < 0 || index >= len(m.Items) {
		return ""
	}
	return menuItemText(m.Items[index], m.Translate)
}

func menuItemText(item MenuItem, translate func(string) string) string {
	if item.TextKey != "" && translate != nil {
		if t := translate(item.TextKey); t != "" {
			return t
		}
	}
	if item.Text != "" {
		return item.Text
	}
	if item.TextKey != "" {
		return item.TextKey
	}
	return item.ID
}

// IndexByID returns the index of the first item matching id, or -1 if not found.
func (m Menu) IndexByID(id string) int {
	if id == "" {
		return -1
	}
	for i := range m.Items {
		if m.Items[i].ID == id {
			return i
		}
	}
	return -1
}

// NextEnabled returns the next item Selectable accepts, moving one item forward for a positive step and one back for a negative one, wrapping around and skipping separators, disabled items and items without an ID. It returns -1 when no item is selectable. An index outside the items, such as -1 for no selection, starts from the matching end.
func (m Menu) NextEnabled(index, step int) int {
	n := len(m.Items)
	if n == 0 {
		return -1
	}
	dir := 1
	if step < 0 {
		dir = -1
	}
	i := index
	if i < 0 || i >= n {
		if dir > 0 {
			i = -1
		} else {
			i = n
		}
	}
	for range n {
		i = ((i+dir)%n + n) % n
		if m.Selectable(i) {
			return i
		}
	}
	return -1
}

// Selectable reports whether index can be activated or opened as a submenu.
func (m Menu) Selectable(index int) bool {
	if index < 0 || index >= len(m.Items) {
		return false
	}
	it := m.Items[index]
	return !it.Disabled && !it.Separator && (it.ID != "" || it.Submenu != nil)
}

// TypeAhead finds the next selectable item after from (wrapping around) whose displayed text
// starts with ch (case-insensitive), or -1 if no selectable item matches.
func (m Menu) TypeAhead(from int, ch rune) int {
	n := len(m.Items)
	if n == 0 || !unicode.IsPrint(ch) || unicode.IsSpace(ch) {
		return -1
	}
	want := unicode.ToLower(ch)
	start := from + 1
	if start < 0 || start >= n {
		start = 0
	}
	for offset := range n {
		i := (start + offset) % n
		if !m.Selectable(i) {
			continue
		}
		label := strings.TrimSpace(m.DisplayText(i))
		if label == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(label)
		if unicode.ToLower(first) == want {
			return i
		}
	}
	return -1
}

// MenuPlacement describes a popup rectangle constrained to a safe area.
type MenuPlacement struct {
	Bounds core.Bounds
	Sheet  bool
}

// MenuPositionMode selects how a popup menu is placed inside the safe area.
type MenuPositionMode uint8

const (
	// MenuAnchorPosition places the popup below Anchor, flipping above or clamping inside SafeArea.
	MenuAnchorPosition MenuPositionMode = iota
	// MenuSheetPosition anchors the popup along the bottom edge of SafeArea (suited for phones).
	MenuSheetPosition
)

// MenuOptions configures how Layers.OpenMenu positions, styles, and dismisses a popup or context menu.
type MenuOptions struct {
	// Anchor is the owner rectangle (in window/canvas coordinates) that the popup opens next to.
	Anchor core.Bounds
	// Mode selects anchored placement (default) or bottom-edge sheet placement (MenuSheetPosition).
	Mode MenuPositionMode
	// SafeArea optionally constrains popup placement inside the layer bounds. Zero uses the full layer bounds (minus SafeInsets).
	SafeArea core.Bounds
	// SafeInsets optionally insets the layer bounds when SafeArea is zero (for example notch or title-bar margins).
	SafeInsets core.Edges
	// Modal blocks pointer, touch, keyboard, and gamepad input from reaching layers below while open.
	// MenuAt, MenuAtPoint, and MenuSheet set Modal to true; set Modal to false for a non-blocking popup layer.
	Modal bool
	// Dim optionally fills a backdrop color behind the popup (MenuSheet defaults to a translucent dim).
	Dim core.Color
	// Backdrop optionally applies real-time backdrop blur behind the popup layer.
	Backdrop *BackdropEffect
	// Theme optionally overrides the popup menu theme; nil inherits from the active layer or DefaultTheme.
	Theme *Theme
	// Translate optionally resolves MenuItem.TextKey when Menu.Translate is nil.
	Translate func(key string) string
	// InitialSelected optionally pre-highlights an item index when the menu opens (negative or unselectable focuses the first selectable item).
	InitialSelected int
	// MinWidth enforces a minimum popup width in points (for example matching a Dropdown's width).
	MinWidth float32
	// OnClose is invoked once when the popup closes.
	OnClose func()
	// OpenClip and CloseClip optionally animate opening and closing the popup layer.
	OpenClip  LayerClip
	CloseClip LayerClip
}

// MenuAt returns modal MenuOptions anchored to owner bounds (placed below, flipping above or shifting to stay inside the safe area).
func MenuAt(owner core.Bounds) MenuOptions {
	return MenuOptions{
		Anchor: owner,
		Mode:   MenuAnchorPosition,
		Modal:  true,
	}
}

// MenuAtPoint returns modal MenuOptions anchored at a single point (such as a mouse right-click or touch long-press position).
func MenuAtPoint(p core.Point) MenuOptions {
	return MenuOptions{
		Anchor: core.Bounds{Origin: p},
		Mode:   MenuAnchorPosition,
		Modal:  true,
	}
}

// MenuSheet returns modal MenuOptions that open from the bottom edge of the safe area, suited for phones.
func MenuSheet() MenuOptions {
	return MenuOptions{
		Mode:  MenuSheetPosition,
		Modal: true,
		Dim:   rgbaColor(0x000000, 0.4),
	}
}

func sanitizeMenuCoord(v core.Points) core.Points {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

func sanitizeMenuExtent(v core.Points) core.Points {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
		return 0
	}
	return v
}

func sanitizeMenuBounds(b core.Bounds) core.Bounds {
	return core.Bounds{
		Origin: core.Point{X: sanitizeMenuCoord(b.Origin.X), Y: sanitizeMenuCoord(b.Origin.Y)},
		Size:   core.Size{Width: sanitizeMenuExtent(b.Size.Width), Height: sanitizeMenuExtent(b.Size.Height)},
	}
}

// PlaceMenu places a popup below owner, flipping above or clamping inside safe.
func PlaceMenu(owner, safe core.Bounds, width, height core.Points) MenuPlacement {
	owner = sanitizeMenuBounds(owner)
	safe = sanitizeMenuBounds(safe)
	width = sanitizeMenuExtent(width)
	height = sanitizeMenuExtent(height)
	if width > safe.Size.Width {
		width = safe.Size.Width
	}
	if height > safe.Size.Height {
		height = safe.Size.Height
	}
	x := owner.Origin.X
	if x+width > safe.Origin.X+safe.Size.Width {
		x = safe.Origin.X + safe.Size.Width - width
	}
	if x < safe.Origin.X {
		x = safe.Origin.X
	}
	y := owner.Origin.Y + owner.Size.Height
	sheet := false
	if y+height > safe.Origin.Y+safe.Size.Height {
		y = owner.Origin.Y - height
	}
	if y+height > safe.Origin.Y+safe.Size.Height {
		y = safe.Origin.Y + safe.Size.Height - height
	}
	if y < safe.Origin.Y {
		y = safe.Origin.Y
		sheet = true
	}
	return MenuPlacement{Bounds: core.Bounds{Origin: core.Point{X: x, Y: y}, Size: core.Size{Width: width, Height: height}}, Sheet: sheet}
}

// PlaceMenuSheet places a bottom-edge sheet popup inside safe.
func PlaceMenuSheet(safe core.Bounds, height core.Points) MenuPlacement {
	safe = sanitizeMenuBounds(safe)
	height = sanitizeMenuExtent(height)
	w := safe.Size.Width
	h := min(height, safe.Size.Height)
	y := safe.Origin.Y + safe.Size.Height - h
	if y < safe.Origin.Y {
		y = safe.Origin.Y
	}
	return MenuPlacement{
		Bounds: core.Bounds{
			Origin: core.Point{X: safe.Origin.X, Y: y},
			Size:   core.Size{Width: w, Height: h},
		},
		Sheet: true,
	}
}

// PlaceSubmenu places a submenu to the right of parentItem, flipping to the left or shifting vertically to stay inside safe.
func PlaceSubmenu(parentItem, safe core.Bounds, width, height core.Points) MenuPlacement {
	parentItem = sanitizeMenuBounds(parentItem)
	safe = sanitizeMenuBounds(safe)
	width = sanitizeMenuExtent(width)
	height = sanitizeMenuExtent(height)
	if width > safe.Size.Width {
		width = safe.Size.Width
	}
	if height > safe.Size.Height {
		height = safe.Size.Height
	}
	x := parentItem.Origin.X + parentItem.Size.Width
	if x+width > safe.Origin.X+safe.Size.Width {
		x = parentItem.Origin.X - width
	}
	if x < safe.Origin.X {
		x = safe.Origin.X
	}
	if x+width > safe.Origin.X+safe.Size.Width {
		x = safe.Origin.X + safe.Size.Width - width
	}
	y := parentItem.Origin.Y
	if y+height > safe.Origin.Y+safe.Size.Height {
		y = safe.Origin.Y + safe.Size.Height - height
	}
	if y < safe.Origin.Y {
		y = safe.Origin.Y
	}
	return MenuPlacement{
		Bounds: core.Bounds{
			Origin: core.Point{X: x, Y: y},
			Size:   core.Size{Width: width, Height: height},
		},
	}
}

func hasImageSource(src core.ImageSource) bool {
	return src.URI != "" || len(src.Data) > 0 || src.Pixels != nil || src.Offscreen != nil
}

func insetBounds(b core.Bounds, e core.Edges) core.Bounds {
	b = sanitizeMenuBounds(b)
	left := sanitizeMenuExtent(e.Left)
	top := sanitizeMenuExtent(e.Top)
	right := sanitizeMenuExtent(e.Right)
	bottom := sanitizeMenuExtent(e.Bottom)
	x := b.Origin.X + left
	y := b.Origin.Y + top
	w := max(core.Points(0), b.Size.Width-left-right)
	h := max(core.Points(0), b.Size.Height-top-bottom)
	return core.Bounds{
		Origin: core.Point{X: x, Y: y},
		Size:   core.Size{Width: w, Height: h},
	}
}

const maxPopupMenuDepth = 16

// --- Interactive popup menu controller (used by Layers.OpenMenu and standalone Root popups) ---

type menuPanel struct {
	menu          Menu
	source        *Menu  // originating submenu pointer, used to guard against cycles
	title         string // parent item label shown in sheet-mode back header when depth > 0
	parentItemIdx int    // item index in the parent panel that opened this submenu
	selected      int
	hovered       int
	openSubIdx    int // item index whose submenu is currently open (-1 if none)

	placement     MenuPlacement
	contentHeight float32
	scrollY       float32
	backRect      core.Bounds
	itemRects     []core.Bounds

	hasCheck   bool
	hasIcon    bool
	hasSubmenu bool
}

type popupMenu struct {
	opts     MenuOptions
	onSelect func(id string)
	closeFn  func()
	theme    *Theme

	bounds core.Bounds
	panels []*menuPanel

	pressedPanel int
	pressedItem  int
	pressedBack  bool
}

func newPopupMenu(menu Menu, opts MenuOptions, theme *Theme, onSelect func(id string), closeFn func()) *popupMenu {
	if menu.Translate == nil && opts.Translate != nil {
		menu.Translate = opts.Translate
	}
	initial := -1
	if opts.InitialSelected >= 0 && opts.InitialSelected < len(menu.Items) && menu.Selectable(opts.InitialSelected) {
		initial = opts.InitialSelected
	} else {
		initial = menu.NextEnabled(-1, 1)
	}
	rootPanel := &menuPanel{
		menu:          menu,
		parentItemIdx: -1,
		selected:      initial,
		hovered:       -1,
		openSubIdx:    -1,
	}
	return &popupMenu{
		opts:         opts,
		onSelect:     onSelect,
		closeFn:      closeFn,
		theme:        theme,
		panels:       []*menuPanel{rootPanel},
		pressedPanel: -1,
		pressedItem:  -1,
	}
}

func (pm *popupMenu) resolvedTheme() Theme {
	if pm.opts.Theme != nil {
		return resolveTheme(pm.opts.Theme)
	}
	return resolveTheme(pm.theme)
}

func (pm *popupMenu) safeBounds(bounds core.Bounds) core.Bounds {
	if pm.opts.SafeArea.Size.Width > 0 && pm.opts.SafeArea.Size.Height > 0 {
		return pm.opts.SafeArea
	}
	if pm.opts.SafeInsets != (core.Edges{}) {
		return insetBounds(bounds, pm.opts.SafeInsets)
	}
	return bounds
}

func (pm *popupMenu) activePanel() *menuPanel {
	if len(pm.panels) == 0 {
		return nil
	}
	return pm.panels[len(pm.panels)-1]
}

func (pm *popupMenu) rootBounds() core.Bounds {
	if len(pm.panels) == 0 {
		return core.Bounds{}
	}
	return pm.panels[0].placement.Bounds
}

func (pm *popupMenu) submenuBounds() core.Bounds {
	if len(pm.panels) <= 1 {
		return core.Bounds{}
	}
	return pm.panels[len(pm.panels)-1].placement.Bounds
}

func (pm *popupMenu) isSheet() bool {
	if len(pm.panels) == 0 {
		return pm.opts.Mode == MenuSheetPosition
	}
	return pm.panels[0].placement.Sheet
}

func (pm *popupMenu) layout(bounds core.Bounds) {
	if pm == nil {
		return
	}
	pm.bounds = bounds
	if bounds.Size.Width <= 0 || bounds.Size.Height <= 0 {
		return
	}
	th := pm.resolvedTheme()
	safe := pm.safeBounds(bounds)
	for k, panel := range pm.panels {
		pm.layoutPanel(k, panel, safe, &th)
	}
}

func (pm *popupMenu) layoutPanel(depth int, panel *menuPanel, safe core.Bounds, th *Theme) {
	const (
		panelPad  float32 = 6
		horizPad  float32 = 10
		colGap    float32 = 8
		sepHeight float32 = 9
		arrowW    float32 = 10
	)
	font := resolveFont(core.Font{}, th.Font, th.TextScale)
	rowH := max(float32(font.Size)+th.Padding, 32)
	if pm.opts.Mode == MenuSheetPosition {
		rowH = max(rowH, 44)
	}
	checkSize := max(float32(font.Size)*1.0, 15)
	iconSize := max(float32(font.Size)*1.1, 16)

	panel.hasCheck = false
	panel.hasIcon = false
	panel.hasSubmenu = false
	var maxTextW float32
	for i := range panel.menu.Items {
		it := panel.menu.Items[i]
		if it.Separator {
			continue
		}
		if it.Check != CheckNone || it.Checked {
			panel.hasCheck = true
		}
		if hasImageSource(it.Icon) {
			panel.hasIcon = true
		}
		if it.Submenu != nil {
			panel.hasSubmenu = true
		}
		label := panel.menu.DisplayText(i)
		tw, _ := measureText(label, font, th)
		if tw > maxTextW {
			maxTextW = tw
		}
	}

	prefW := 2*panelPad + 2*horizPad + maxTextW
	if panel.hasCheck {
		prefW += checkSize + colGap
	}
	if panel.hasIcon {
		prefW += iconSize + colGap
	}
	if panel.hasSubmenu {
		prefW += colGap + arrowW
	}
	if depth == 0 && pm.opts.MinWidth > prefW {
		prefW = pm.opts.MinWidth
	}
	if prefW < 120 {
		prefW = 120
	}

	hasBackHeader := pm.opts.Mode == MenuSheetPosition && depth > 0
	var headerH float32
	if hasBackHeader {
		headerH = rowH
	}

	var itemsH float32
	for _, it := range panel.menu.Items {
		if it.Separator {
			itemsH += sepHeight
		} else {
			itemsH += rowH
		}
	}
	prefH := 2*panelPad + headerH + itemsH
	panel.contentHeight = itemsH

	if depth == 0 {
		if pm.opts.Mode == MenuSheetPosition {
			panel.placement = PlaceMenuSheet(safe, core.Points(prefH))
		} else {
			panel.placement = PlaceMenu(pm.opts.Anchor, safe, core.Points(prefW), core.Points(prefH))
		}
	} else if pm.opts.Mode == MenuSheetPosition {
		panel.placement = PlaceMenuSheet(safe, core.Points(prefH))
	} else {
		parent := pm.panels[depth-1]
		var parentRect core.Bounds
		if panel.parentItemIdx >= 0 && panel.parentItemIdx < len(parent.itemRects) {
			parentRect = parent.itemRects[panel.parentItemIdx]
		} else {
			parentRect = parent.placement.Bounds
		}
		panel.placement = PlaceSubmenu(parentRect, safe, core.Points(prefW), core.Points(prefH))
	}

	pb := panel.placement.Bounds
	innerX := float32(pb.Origin.X) + panelPad
	innerW := max(0, float32(pb.Size.Width)-2*panelPad)
	innerTop := float32(pb.Origin.Y) + panelPad
	innerAvailH := max(0, float32(pb.Size.Height)-2*panelPad-headerH)

	if hasBackHeader {
		panel.backRect = core.Bounds{
			Origin: core.Point{X: core.Points(innerX), Y: core.Points(innerTop)},
			Size:   core.Size{Width: core.Points(innerW), Height: core.Points(headerH)},
		}
		innerTop += headerH
	} else {
		panel.backRect = core.Bounds{}
	}

	// Clamp scroll offset and keep selected item visible.
	maxScroll := max(0, itemsH-innerAvailH)
	panel.scrollY = clampf(panel.scrollY, 0, maxScroll)

	if cap(panel.itemRects) < len(panel.menu.Items) {
		panel.itemRects = make([]core.Bounds, len(panel.menu.Items))
	} else {
		panel.itemRects = panel.itemRects[:len(panel.menu.Items)]
	}

	// Ensure selected item is scrolled into view when the panel is clamped to safe height.
	if panel.selected >= 0 && panel.selected < len(panel.menu.Items) && maxScroll > 0 {
		var selTop, selH float32
		for i := range panel.menu.Items {
			h := rowH
			if panel.menu.Items[i].Separator {
				h = sepHeight
			}
			if i == panel.selected {
				selH = h
				break
			}
			selTop += h
		}
		if selTop < panel.scrollY {
			panel.scrollY = selTop
		} else if selTop+selH > panel.scrollY+innerAvailH {
			panel.scrollY = selTop + selH - innerAvailH
		}
		panel.scrollY = clampf(panel.scrollY, 0, maxScroll)
	}

	y := innerTop - panel.scrollY
	for i, it := range panel.menu.Items {
		h := rowH
		if it.Separator {
			h = sepHeight
		}
		panel.itemRects[i] = core.Bounds{
			Origin: core.Point{X: core.Points(innerX), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(innerW), Height: core.Points(h)},
		}
		y += h
	}
}

func (pm *popupMenu) draw(d *core.Drawing, bounds core.Bounds) {
	if pm == nil || d == nil {
		return
	}
	pm.layout(bounds)
	th := pm.resolvedTheme()

	startIdx := 0
	if pm.opts.Mode == MenuSheetPosition && len(pm.panels) > 1 {
		// In phone sheet mode, render only the active submenu sheet (with its back header) so sheets don't stack awkwardly.
		startIdx = len(pm.panels) - 1
	}

	for k := startIdx; k < len(pm.panels); k++ {
		pm.drawPanel(d, k, pm.panels[k], &th)
	}
}

func (pm *popupMenu) drawPanel(d *core.Drawing, depth int, panel *menuPanel, th *Theme) {
	pb := panel.placement.Bounds
	x, y := float32(pb.Origin.X), float32(pb.Origin.Y)
	w, h := float32(pb.Size.Width), float32(pb.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	radius := resolveRadius(0, th.CornerRadius)
	if panel.placement.Sheet && pm.opts.Mode == MenuSheetPosition {
		radius = max(radius, 12)
	}

	d.Save()
	// Subtle elevation shadow behind the popup surface.
	shadow := rectPath(x, y+3, w, h, radius)
	d.SetFillColor(rgbaColor(0x000000, 0.35)).FillPath(shadow, core.NonZero)

	shape := rectPath(x, y, w, h, radius)
	bg := th.PanelBackground
	if bg != 0 && bg != core.Transparent && (bg&0xff) < 0xff {
		// Popup menus float over arbitrary widgets; keep their surface opaque for crisp legibility.
		bg = bg.Over(core.RGB(0x0f172a))
	}
	d.SetFillColor(bg).FillPath(shape, core.NonZero)
	if th.PanelBorder != 0 && th.PanelBorder != core.Transparent && th.BorderWidth > 0 {
		d.SetStrokeColor(th.PanelBorder).SetLineWidth(th.BorderWidth).StrokePath(shape)
	}

	font := resolveFont(core.Font{}, th.Font, th.TextScale)
	checkSize := max(float32(font.Size)*1.0, 15)
	iconSize := max(float32(font.Size)*1.1, 16)
	const (
		horizPad float32 = 10
		colGap   float32 = 8
		arrowW   float32 = 10
	)
	isActivePanel := depth == len(pm.panels)-1

	// Optional sheet-mode back header.
	if panel.backRect.Size.Width > 0 && panel.backRect.Size.Height > 0 {
		br := panel.backRect
		bx, by := float32(br.Origin.X), float32(br.Origin.Y)
		bw, bh := float32(br.Size.Width), float32(br.Size.Height)
		if pm.pressedBack && isActivePanel {
			d.SetFillColor(th.Active).FillPath(rectPath(bx, by, bw, bh, max(0, radius-2)), core.NonZero)
		}
		// Left chevron.
		drawMenuChevron(d, bx+horizPad+2, by+float32(bh/2), 5, false, th.MutedText)
		backTitle := panel.title
		if backTitle == "" {
			backTitle = "Back"
		}
		drawText(d, nil, th, TextDrawParams{
			Text:     backTitle,
			X:        bx + horizPad + 16,
			Y:        by + float32(bh/2),
			Font:     font,
			Color:    th.MutedText,
			Effects:  th.TextEffects,
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			Bounds:   br,
		})
		// Divider under back header.
		sepY := by + bh - 0.5
		d.SetStrokeColor(th.PanelBorder).SetLineWidth(1).StrokePath(
			new(core.Path).MoveTo(bx+4, sepY).LineTo(bx+bw-4, sepY),
		)
	}

	// Clip item area inside the panel so scrolling never bleeds outside.
	clipY := y + 6
	if panel.backRect.Size.Height > 0 {
		clipY = float32(panel.backRect.Origin.Y + panel.backRect.Size.Height)
	}
	clipH := max(0, (y+h-6)-clipY)
	d.Save()
	d.ClipPath(rectPath(x+2, clipY, max(0, w-4), clipH, max(0, radius-2)), core.NonZero)

	for i, it := range panel.menu.Items {
		if i >= len(panel.itemRects) {
			break
		}
		r := panel.itemRects[i]
		rx, ry := float32(r.Origin.X), float32(r.Origin.Y)
		rw, rh := float32(r.Size.Width), float32(r.Size.Height)
		if ry+rh < clipY || ry > clipY+clipH {
			continue
		}

		if it.Separator {
			sy := ry + float32(rh/2)
			d.SetStrokeColor(th.PanelBorder).SetLineWidth(1).StrokePath(
				new(core.Path).MoveTo(rx+6, sy).LineTo(rx+rw-6, sy),
			)
			continue
		}

		rowRadius := max(0, radius-2)
		isSelected := i == panel.selected
		isHovered := i == panel.hovered
		isPressed := pm.pressedPanel == depth && pm.pressedItem == i
		isOpenParent := !isActivePanel && i == panel.openSubIdx

		if !it.Disabled {
			switch {
			case isPressed:
				d.SetFillColor(th.Active).FillPath(rectPath(rx, ry, rw, rh, rowRadius), core.NonZero)
			case isSelected || isHovered || isOpenParent:
				d.SetFillColor(th.Hover).FillPath(rectPath(rx, ry, rw, rh, rowRadius), core.NonZero)
			}
			if isActivePanel && isSelected {
				drawFocusRing(d, r, rowRadius, th)
			}
		}

		textColor := th.Text
		if it.Disabled {
			textColor = th.DisabledText
		}

		cx := rx + horizPad
		cy := ry + float32(rh/2)

		if panel.hasCheck {
			drawMenuItemCheck(d, cx, cy, checkSize, it.Check, it.Checked, it.Disabled, th)
			cx += checkSize + colGap
		}

		if panel.hasIcon {
			if hasImageSource(it.Icon) {
				d.Save()
				if it.Disabled {
					d.SetAlpha(0.45)
				}
				iy := cy - float32(iconSize/2)
				if it.IconSrc.Size.Width > 0 && it.IconSrc.Size.Height > 0 {
					d.DrawImageFrom(
						it.Icon,
						float32(it.IconSrc.Origin.X), float32(it.IconSrc.Origin.Y),
						float32(it.IconSrc.Size.Width), float32(it.IconSrc.Size.Height),
						cx, iy, iconSize, iconSize,
					)
				} else {
					d.DrawImageIn(it.Icon, cx, iy, iconSize, iconSize)
				}
				d.Restore()
			}
			cx += iconSize + colGap
		}

		label := panel.menu.DisplayText(i)
		if label != "" {
			drawText(d, nil, th, TextDrawParams{
				Text:     label,
				X:        cx,
				Y:        cy,
				Font:     font,
				Color:    textColor,
				Effects:  th.TextEffects,
				Align:    core.TextAlignStart,
				Baseline: core.BaselineMiddle,
				Bounds:   r,
			})
		}

		if it.Submenu != nil {
			arrowColor := th.MutedText
			if isSelected || isOpenParent {
				arrowColor = th.Text
			}
			if it.Disabled {
				arrowColor = th.DisabledText
			}
			drawMenuChevron(d, rx+rw-horizPad-arrowW/2, cy, 4.5, true, arrowColor)
		}
	}

	d.Restore()
	d.Restore()
}

func drawMenuItemCheck(d *core.Drawing, x, cy, size float32, kind MenuCheck, checked, disabled bool, th *Theme) {
	accent := th.Accent
	border := th.Border
	track := th.Track
	mark := th.Text
	if disabled {
		accent = th.DisabledText
		border = th.DisabledText
		track = th.Disabled
		mark = th.DisabledText
	}

	switch kind {
	case CheckBox:
		by := cy - float32(size/2)
		box := rectPath(x, by, size, size, min(3, size/4))
		fill := track
		stroke := border
		if checked {
			fill = accent
			stroke = accent
		}
		d.SetFillColor(fill).FillPath(box, core.NonZero)
		d.SetStrokeColor(stroke).SetLineWidth(1.5).StrokePath(box)
		if checked {
			check := new(core.Path).
				MoveTo(x+float32(size*0.22), by+float32(size*0.52)).
				LineTo(x+float32(size*0.44), by+float32(size*0.74)).
				LineTo(x+float32(size*0.80), by+float32(size*0.28))
			d.SetStrokeColor(mark).
				SetLineWidth(max(1.8, size*0.13)).
				SetLineCap(core.CapRound).
				SetLineJoin(core.JoinRound).
				StrokePath(check)
		}
	case CheckRadio:
		r := float32(size / 2)
		cx := x + r
		ring := new(core.Path).Arc(cx, cy, r-0.75, 0, 2*math.Pi, false)
		d.SetFillColor(track).FillPath(ring, core.NonZero)
		stroke := border
		if checked {
			stroke = accent
		}
		d.SetStrokeColor(stroke).SetLineWidth(1.5).StrokePath(ring)
		if checked {
			dot := new(core.Path).Arc(cx, cy, max(2.5, r*0.45), 0, 2*math.Pi, false)
			d.SetFillColor(accent).FillPath(dot, core.NonZero)
		}
	default:
		if checked {
			by := cy - float32(size/2)
			check := new(core.Path).
				MoveTo(x+float32(size*0.18), by+float32(size*0.52)).
				LineTo(x+float32(size*0.42), by+float32(size*0.76)).
				LineTo(x+float32(size*0.84), by+float32(size*0.26))
			d.SetStrokeColor(accent).
				SetLineWidth(max(2.0, size*0.14)).
				SetLineCap(core.CapRound).
				SetLineJoin(core.JoinRound).
				StrokePath(check)
		}
	}
}

func drawMenuChevron(d *core.Drawing, cx, cy, half float32, pointRight bool, col core.Color) {
	p := new(core.Path)
	if pointRight {
		p.MoveTo(cx-float32(half*0.5), cy-half).
			LineTo(cx+float32(half*0.5), cy).
			LineTo(cx-float32(half*0.5), cy+half)
	} else {
		p.MoveTo(cx+float32(half*0.5), cy-half).
			LineTo(cx-float32(half*0.5), cy).
			LineTo(cx+float32(half*0.5), cy+half)
	}
	d.SetStrokeColor(col).
		SetLineWidth(1.8).
		SetLineCap(core.CapRound).
		SetLineJoin(core.JoinRound).
		StrokePath(p)
}

func (pm *popupMenu) containsPoint(p core.Point) bool {
	if pm == nil {
		return false
	}
	startIdx := 0
	if pm.opts.Mode == MenuSheetPosition && len(pm.panels) > 1 {
		startIdx = len(pm.panels) - 1
	}
	for k := len(pm.panels) - 1; k >= startIdx; k-- {
		b := pm.panels[k].placement.Bounds
		if b.Size.Width > 0 && b.Size.Height > 0 && b.Contains(p) {
			return true
		}
	}
	return false
}

func (pm *popupMenu) hitPanel(p core.Point) (panelIdx int, itemIdx int, hitBack bool) {
	startIdx := 0
	if pm.opts.Mode == MenuSheetPosition && len(pm.panels) > 1 {
		startIdx = len(pm.panels) - 1
	}
	for k := len(pm.panels) - 1; k >= startIdx; k-- {
		panel := pm.panels[k]
		pb := panel.placement.Bounds
		if pb.Size.Width <= 0 || pb.Size.Height <= 0 || !pb.Contains(p) {
			continue
		}
		if panel.backRect.Size.Width > 0 && panel.backRect.Size.Height > 0 && panel.backRect.Contains(p) {
			return k, -1, true
		}
		clipTop := pb.Origin.Y + 6
		if panel.backRect.Size.Height > 0 {
			clipTop = panel.backRect.Origin.Y + panel.backRect.Size.Height
		}
		clipBottom := pb.Origin.Y + pb.Size.Height - 6
		if p.Y >= clipTop && p.Y <= clipBottom {
			for i, r := range panel.itemRects {
				if r.Size.Width > 0 && r.Size.Height > 0 && r.Contains(p) {
					return k, i, false
				}
			}
		}
		return k, -1, false
	}
	return -1, -1, false
}

func (pm *popupMenu) openSubmenuAt(panelIdx, itemIdx int) bool {
	if panelIdx < 0 || panelIdx >= len(pm.panels) {
		return false
	}
	parent := pm.panels[panelIdx]
	if !parent.menu.Selectable(itemIdx) {
		return false
	}
	it := parent.menu.Items[itemIdx]
	if it.Submenu == nil {
		return false
	}
	// If this exact submenu is already open right above panelIdx, keep it.
	if panelIdx+1 < len(pm.panels) && parent.openSubIdx == itemIdx {
		return true
	}
	// Refuse excessively deep chains and cyclic submenu graphs.
	if panelIdx+1 >= maxPopupMenuDepth {
		return false
	}
	for k := 0; k <= panelIdx; k++ {
		if pm.panels[k].source == it.Submenu {
			return false
		}
		existing := pm.panels[k].menu.Items
		if len(existing) > 0 && len(existing) == len(it.Submenu.Items) && &existing[0] == &it.Submenu.Items[0] {
			return false
		}
	}
	// Close any sibling submenu at panelIdx+1 and beyond.
	pm.panels = pm.panels[:panelIdx+1]
	parent.openSubIdx = itemIdx

	sub := *it.Submenu
	if sub.Translate == nil {
		sub.Translate = parent.menu.Translate
	}
	if sub.Translate == nil {
		sub.Translate = pm.opts.Translate
	}
	subPanel := &menuPanel{
		menu:          sub,
		source:        it.Submenu,
		title:         parent.menu.DisplayText(itemIdx),
		parentItemIdx: itemIdx,
		selected:      sub.NextEnabled(-1, 1),
		hovered:       -1,
		openSubIdx:    -1,
	}
	pm.panels = append(pm.panels, subPanel)
	if pm.bounds.Size.Width > 0 && pm.bounds.Size.Height > 0 {
		pm.layout(pm.bounds)
	}
	return true
}

func (pm *popupMenu) closeSubmenu() bool {
	if len(pm.panels) <= 1 {
		return false
	}
	pm.panels = pm.panels[:len(pm.panels)-1]
	top := pm.panels[len(pm.panels)-1]
	if top.openSubIdx >= 0 && top.openSubIdx < len(top.menu.Items) {
		top.selected = top.openSubIdx
	}
	top.openSubIdx = -1
	pm.pressedPanel = -1
	pm.pressedItem = -1
	pm.pressedBack = false
	return true
}

func (pm *popupMenu) activateItem(panelIdx, itemIdx int) bool {
	if panelIdx < 0 || panelIdx >= len(pm.panels) {
		return false
	}
	panel := pm.panels[panelIdx]
	if !panel.menu.Selectable(itemIdx) {
		return false
	}
	it := panel.menu.Items[itemIdx]
	if it.Submenu != nil {
		return pm.openSubmenuAt(panelIdx, itemIdx)
	}
	id := it.ID
	if pm.closeFn != nil {
		pm.closeFn()
	}
	if pm.onSelect != nil {
		pm.onSelect(id)
	}
	return true
}

func (pm *popupMenu) back() bool {
	if pm.closeSubmenu() {
		return true
	}
	if pm.closeFn != nil {
		pm.closeFn()
	}
	return true
}

func (pm *popupMenu) handleAction(action NavAction) bool {
	panel := pm.activePanel()
	if panel == nil {
		return false
	}
	switch action {
	case NavUp:
		if next := panel.menu.NextEnabled(panel.selected, -1); next >= 0 {
			panel.selected = next
			if pm.bounds.Size.Width > 0 && pm.bounds.Size.Height > 0 {
				pm.layout(pm.bounds)
			}
			return true
		}
		return false
	case NavDown:
		if next := panel.menu.NextEnabled(panel.selected, 1); next >= 0 {
			panel.selected = next
			if pm.bounds.Size.Width > 0 && pm.bounds.Size.Height > 0 {
				pm.layout(pm.bounds)
			}
			return true
		}
		return false
	case NavRight:
		if panel.selected >= 0 && panel.selected < len(panel.menu.Items) && panel.menu.Items[panel.selected].Submenu != nil {
			return pm.openSubmenuAt(len(pm.panels)-1, panel.selected)
		}
		return false
	case NavLeft:
		return pm.closeSubmenu()
	case NavConfirm:
		return pm.activateItem(len(pm.panels)-1, panel.selected)
	case NavBack:
		return pm.back()
	default:
		return false
	}
}

func (pm *popupMenu) onKeyDown(ev core.KeyEvent) bool {
	panel := pm.activePanel()
	if panel == nil {
		return false
	}
	raw := ev.Key
	key := strings.ToLower(strings.TrimSpace(raw))
	switch key {
	case "escape", "esc", "back":
		return pm.back()
	case "up", "arrowup":
		return pm.handleAction(NavUp)
	case "down", "arrowdown":
		return pm.handleAction(NavDown)
	case "right", "arrowright":
		return pm.handleAction(NavRight)
	case "left", "arrowleft":
		return pm.handleAction(NavLeft)
	case "home":
		if first := panel.menu.NextEnabled(-1, 1); first >= 0 {
			panel.selected = first
			if pm.bounds.Size.Width > 0 && pm.bounds.Size.Height > 0 {
				pm.layout(pm.bounds)
			}
			return true
		}
		return false
	case "end":
		if last := panel.menu.NextEnabled(-1, -1); last >= 0 {
			panel.selected = last
			if pm.bounds.Size.Width > 0 && pm.bounds.Size.Height > 0 {
				pm.layout(pm.bounds)
			}
			return true
		}
		return false
	case "enter", "return", "space", " ":
		return pm.handleAction(NavConfirm)
	default:
		// Type-ahead by first letter on keyboards.
		if !ev.Modifiers.Control && !ev.Modifiers.Platform && !ev.Modifiers.Alt && utf8.RuneCountInString(raw) == 1 {
			r, _ := utf8.DecodeRuneInString(raw)
			if idx := panel.menu.TypeAhead(panel.selected, r); idx >= 0 {
				panel.selected = idx
				if pm.bounds.Size.Width > 0 && pm.bounds.Size.Height > 0 {
					pm.layout(pm.bounds)
				}
				return true
			}
		}
		return false
	}
}

func (pm *popupMenu) onPointerMove(p core.Point) bool {
	panelIdx, itemIdx, _ := pm.hitPanel(p)
	for _, panel := range pm.panels {
		panel.hovered = -1
	}
	if panelIdx < 0 {
		return false
	}
	panel := pm.panels[panelIdx]
	if itemIdx >= 0 && panel.menu.Selectable(itemIdx) {
		panel.hovered = itemIdx
		panel.selected = itemIdx
		if panelIdx < len(pm.panels)-1 && itemIdx != panel.openSubIdx {
			pm.panels = pm.panels[:panelIdx+1]
			panel.openSubIdx = -1
		}
		if panel.menu.Items[itemIdx].Submenu != nil {
			pm.openSubmenuAt(panelIdx, itemIdx)
		}
	}
	return true
}

func (pm *popupMenu) onPointerDown(p core.Point) bool {
	panelIdx, itemIdx, hitBack := pm.hitPanel(p)
	pm.pressedPanel = -1
	pm.pressedItem = -1
	pm.pressedBack = false
	if panelIdx < 0 {
		return false
	}
	if hitBack {
		pm.pressedPanel = panelIdx
		pm.pressedBack = true
		return true
	}
	panel := pm.panels[panelIdx]
	if itemIdx >= 0 && panel.menu.Selectable(itemIdx) {
		panel.selected = itemIdx
		panel.hovered = itemIdx
		pm.pressedPanel = panelIdx
		pm.pressedItem = itemIdx
		if panelIdx < len(pm.panels)-1 && itemIdx != panel.openSubIdx {
			pm.panels = pm.panels[:panelIdx+1]
			panel.openSubIdx = -1
		}
		if panel.menu.Items[itemIdx].Submenu != nil {
			pm.openSubmenuAt(panelIdx, itemIdx)
		}
	}
	return true
}

func (pm *popupMenu) onPointerUp(p core.Point) bool {
	wasPanel := pm.pressedPanel
	wasItem := pm.pressedItem
	wasBack := pm.pressedBack
	pm.pressedPanel = -1
	pm.pressedItem = -1
	pm.pressedBack = false

	panelIdx, itemIdx, hitBack := pm.hitPanel(p)
	if wasBack {
		if hitBack && panelIdx == wasPanel {
			pm.closeSubmenu()
		}
		return true
	}
	if wasPanel >= 0 && wasItem >= 0 {
		if panelIdx == wasPanel && itemIdx == wasItem {
			panel := pm.panels[panelIdx]
			if panel.menu.Selectable(itemIdx) {
				if panel.menu.Items[itemIdx].Submenu != nil {
					pm.openSubmenuAt(panelIdx, itemIdx)
				} else {
					pm.activateItem(panelIdx, itemIdx)
				}
			}
		}
		return true
	}
	return panelIdx >= 0
}

func (pm *popupMenu) onPress(ev core.PressEvent) bool {
	if ev.Keyboard {
		return pm.handleAction(NavConfirm)
	}
	panelIdx, itemIdx, hitBack := pm.hitPanel(ev.Position)
	if panelIdx < 0 {
		return false
	}
	if hitBack {
		return pm.closeSubmenu()
	}
	if itemIdx >= 0 {
		panel := pm.panels[panelIdx]
		if panel.menu.Selectable(itemIdx) {
			panel.selected = itemIdx
			return pm.activateItem(panelIdx, itemIdx)
		}
	}
	return true
}

func (pm *popupMenu) clearPointerState() {
	if pm == nil {
		return
	}
	for _, panel := range pm.panels {
		panel.hovered = -1
	}
	pm.pressedPanel = -1
	pm.pressedItem = -1
	pm.pressedBack = false
}
