package gamewidget

import "github.com/nsgo-dev/nsgo/core"

const (
	defaultTabHeight  float32 = 32
	defaultTabSpacing float32 = 6
)

// Tab defines a single page inside a Tabs container.
type Tab struct {
	// Text is the label displayed on the tab bar button.
	Text string
	// TextKey is an optional localization key used by screen files and SetTextLookup.
	TextKey string
	// Child is the page widget displayed when this tab is selected.
	Child Widget
	// Disabled prevents activating or focusing this tab's button.
	Disabled bool
}

// Tabs displays a focusable horizontal tab bar above the currently selected tab's Child page.
// Players switch pages by clicking/tapping tab buttons, focusing the tab bar and pressing Confirm,
// or triggering NavPrevTab / NavNextTab (LB/RB on gamepads, '[' / ']' on keyboards).
type Tabs struct {
	Tabs           []Tab
	Selected       int
	OnChange       func(index int)
	TabHeight      float32
	TabSpacing     float32
	Spacing        float32
	Padding        core.Edges
	ContentPadding core.Edges
	Disabled       bool
	FocusOrder     int
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Background     core.Color
	Border         core.Color
	CornerRadius   float32
	// Variation names a panel variation in Theme.Styles drawn as the tab content frame in place of the theme's panel style.
	Variation      string
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	TabFrameDrawer func(index int, active bool) FrameDrawer
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind the tab content pane.
	Backdrop      *BackdropEffect
	Transform     Transform
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds        core.Bounds
	contentBounds core.Bounds
	tabBar        *HBox
	buttons       []*Button
	children      []Widget
	theme         Theme
	hasTheme      bool
	attachedRoot  *Root
}

// Bounds returns the tabs container's laid-out rectangle.
func (t *Tabs) Bounds() core.Bounds               { return t.bounds }
func (t *Tabs) widgetTransform() *Transform       { return &t.Transform }
func (t *Tabs) widgetBackdrop() *BackdropEffect   { return t.Backdrop }
func (t *Tabs) contextMenuFunc() func(core.Point) { return t.OnContextMenu }

func (t *Tabs) spec() layoutSpec {
	return layoutSpec{
		Width:     t.Width,
		Height:    t.Height,
		MinWidth:  t.MinWidth,
		MinHeight: t.MinHeight,
		Flex:      t.Flex,
		Align:     t.Align,
		Hidden:    t.Hidden,
	}
}

func (t *Tabs) focusable() bool         { return false }
func (t *Tabs) childWidgets() []Widget  { return t.ChildWidgets() }
func (t *Tabs) setBounds(r core.Bounds) { t.bounds = r }

// TabCount returns the number of tabs configured on t.
func (t *Tabs) TabCount() int { return len(t.Tabs) }

// TabButton returns the tab-bar Button for index, or nil if out of range.
func (t *Tabs) TabButton(index int) *Button {
	t.syncTabBar()
	if index < 0 || index >= len(t.buttons) {
		return nil
	}
	return t.buttons[index]
}

// ChildWidgets returns the tab bar followed by the currently selected tab's Child (if non-nil).
func (t *Tabs) ChildWidgets() []Widget {
	t.syncTabBar()
	return t.children
}

func (t *Tabs) effectiveSelected() int {
	if len(t.Tabs) == 0 {
		return 0
	}
	if t.Selected < 0 || t.Selected >= len(t.Tabs) {
		return 0
	}
	return t.Selected
}

func (t *Tabs) effectiveTabHeight() float32 {
	if isPositiveFinite32(t.TabHeight) {
		return t.TabHeight
	}
	return defaultTabHeight
}

func (t *Tabs) effectiveTabSpacing() float32 {
	if isPositiveFinite32(t.TabSpacing) {
		return t.TabSpacing
	}
	if t.TabSpacing < 0 {
		return 0
	}
	return defaultTabSpacing
}

// Refresh synchronizes tab button labels, disabled state, and active selection with t.Tabs and t.Selected.
func (t *Tabs) Refresh() {
	t.syncTabBar()
}

// Select switches the active tab to index (clamped or ignored if out of range / disabled) and
// invokes OnChange when the selected index changes. Returns true if index is valid and enabled.
func (t *Tabs) Select(index int) bool {
	if t.Disabled || index < 0 || index >= len(t.Tabs) || t.Tabs[index].Disabled {
		return false
	}
	prev := t.effectiveSelected()
	wasOnTabBar := false
	wasInContent := false
	if t.attachedRoot != nil {
		if cur := t.attachedRoot.Focused(); cur != nil {
			for _, btn := range t.buttons {
				if cur == btn {
					wasOnTabBar = true
					break
				}
			}
			if !wasOnTabBar && prev < len(t.Tabs) && t.Tabs[prev].Child != nil && widgetContainsTarget(t.Tabs[prev].Child, cur) {
				wasInContent = true
			}
		}
	}

	t.Selected = index
	t.syncTabBar()
	if t.bounds.Size.Width > 0 && t.bounds.Size.Height > 0 {
		th := t.theme
		if !t.hasTheme {
			th = DefaultTheme()
		}
		t.layout(t.bounds, &th)
	}
	if t.attachedRoot != nil {
		if wasOnTabBar && index < len(t.buttons) {
			t.attachedRoot.SetFocus(t.buttons[index])
		} else if wasInContent {
			var pageFocusables []Widget
			if ch := t.Tabs[index].Child; ch != nil && !ch.spec().Hidden {
				collectFocusables(ch, &pageFocusables)
			}
			if len(pageFocusables) > 0 {
				t.attachedRoot.SetFocus(pageFocusables[0])
			} else if index < len(t.buttons) {
				t.attachedRoot.SetFocus(t.buttons[index])
			}
		}
	}
	if prev != index && t.OnChange != nil {
		t.OnChange(index)
	}
	return true
}

// NextTab switches to the next enabled tab, wrapping from the last tab back to the first.
func (t *Tabs) NextTab() bool {
	return t.stepTab(1)
}

// PrevTab switches to the previous enabled tab, wrapping from the first tab back to the last.
func (t *Tabs) PrevTab() bool {
	return t.stepTab(-1)
}

func (t *Tabs) stepTab(delta int) bool {
	n := len(t.Tabs)
	if t.Disabled || n == 0 || delta == 0 {
		return false
	}
	cur := t.effectiveSelected()
	for step := 1; step <= n; step++ {
		cand := modInt(cur+delta*step, n)
		if !t.Tabs[cand].Disabled {
			if cand == cur && n == 1 {
				return false
			}
			return t.Select(cand)
		}
	}
	return false
}

func (t *Tabs) syncTabBar() {
	if t.tabBar == nil {
		t.tabBar = &HBox{}
	}
	tabH := t.effectiveTabHeight()
	t.tabBar.Height = tabH
	t.tabBar.Spacing = t.effectiveTabSpacing()
	t.tabBar.Align = AlignStretch
	t.tabBar.Hidden = t.Hidden

	n := len(t.Tabs)
	if len(t.buttons) != n {
		nextBtns := make([]*Button, n)
		for i := range n {
			if i < len(t.buttons) && t.buttons[i] != nil {
				nextBtns[i] = t.buttons[i]
			} else {
				nextBtns[i] = &Button{}
			}
		}
		t.buttons = nextBtns
	}

	sel := t.effectiveSelected()
	if n > 0 && sel != t.Selected {
		t.Selected = sel
	}

	barChildren := make([]Widget, n)
	for i := range n {
		idx := i
		tab := t.Tabs[i]
		btn := t.buttons[i]
		btn.Text = tab.Text
		btn.Flex = 1
		btn.Height = tabH
		btn.Disabled = t.Disabled || tab.Disabled
		btn.Hidden = t.Hidden
		if t.FocusOrder > 0 {
			btn.FocusOrder = t.FocusOrder
		}
		btn.OnClick = func() {
			t.Select(idx)
		}
		if t.TabFrameDrawer != nil {
			btn.FrameDrawer = t.TabFrameDrawer(idx, idx == sel)
		} else {
			btn.FrameDrawer = t.defaultTabFrameDrawer(idx)
		}
		barChildren[i] = btn
	}
	t.tabBar.Children = barChildren

	t.children = t.children[:0]
	if n > 0 {
		t.children = append(t.children, t.tabBar)
		if activeChild := t.Tabs[sel].Child; activeChild != nil {
			t.children = append(t.children, activeChild)
		}
	}
}

func (t *Tabs) defaultTabFrameDrawer(index int) FrameDrawer {
	return func(d *core.Drawing, b core.Bounds, state WidgetState) {
		th := t.theme
		if !t.hasTheme {
			th = DefaultTheme()
		}
		x, y := float32(b.Origin.X), float32(b.Origin.Y)
		w, h := float32(b.Size.Width), float32(b.Size.Height)
		if w <= 0 || h <= 0 {
			return
		}
		radius := resolveRadius(0, th.CornerRadius)
		shape := rectPath(x, y, w, h, radius)
		fill := th.Background
		border := th.Border
		if t.effectiveSelected() == index {
			fill = th.Accent
			border = th.AccentHover
			if state.Disabled {
				fill = th.Disabled
				border = th.Border
			} else if state.Pressed {
				fill = th.AccentActive
			} else if state.Hovered {
				fill = th.AccentHover
			}
		} else {
			if state.Disabled {
				fill = th.Disabled
			} else if state.Pressed {
				fill = th.Active
				border = th.Accent
			} else if state.Hovered {
				fill = th.Hover
			}
		}
		d.SetFillColor(fill).FillPath(shape, core.NonZero)
		if border != 0 && border != core.Transparent && th.BorderWidth > 0 {
			d.SetStrokeColor(border).SetLineWidth(th.BorderWidth).StrokePath(shape)
		}
	}
}

func (t *Tabs) measure(theme *Theme) core.Size {
	t.syncTabBar()
	if theme != nil {
		t.theme = *theme
		t.hasTheme = true
	}
	padX := nonNegFinite32(float32(t.Padding.Left)) + nonNegFinite32(float32(t.Padding.Right))
	padY := nonNegFinite32(float32(t.Padding.Top)) + nonNegFinite32(float32(t.Padding.Bottom))
	cpadX := nonNegFinite32(float32(t.ContentPadding.Left)) + nonNegFinite32(float32(t.ContentPadding.Right))
	cpadY := nonNegFinite32(float32(t.ContentPadding.Top)) + nonNegFinite32(float32(t.ContentPadding.Bottom))
	gap := nonNegFinite32(t.Spacing)

	var barW, barH float32
	if len(t.Tabs) > 0 {
		bs := t.tabBar.measure(theme)
		barW, barH = float32(bs.Width), float32(bs.Height)
	}

	var maxCW, maxCH float32
	for i := range t.Tabs {
		ch := t.Tabs[i].Child
		if ch == nil || ch.spec().Hidden {
			continue
		}
		cs := ch.measure(theme)
		if float32(cs.Width) > maxCW {
			maxCW = float32(cs.Width)
		}
		if float32(cs.Height) > maxCH {
			maxCH = float32(cs.Height)
		}
	}

	prefW := max(barW, maxCW+cpadX) + padX
	prefH := barH + maxCH + cpadY + padY
	if len(t.Tabs) > 0 {
		prefH += gap
	}
	return applySizeConstraints(prefW, prefH, t.spec())
}

func (t *Tabs) layout(bounds core.Bounds, theme *Theme) {
	t.bounds = bounds
	if theme != nil {
		t.theme = *theme
		t.hasTheme = true
	}
	t.syncTabBar()

	th := t.theme
	if !t.hasTheme {
		th = DefaultTheme()
	}

	bx, by, bw, bh := sanitizeBounds(bounds)
	padL := nonNegFinite32(float32(t.Padding.Left))
	padR := nonNegFinite32(float32(t.Padding.Right))
	padT := nonNegFinite32(float32(t.Padding.Top))
	padB := nonNegFinite32(float32(t.Padding.Bottom))
	innerX := bx + padL
	innerY := by + padT
	innerW := max(0, bw-padL-padR)
	innerH := max(0, bh-padT-padB)

	if len(t.Tabs) == 0 {
		t.contentBounds = core.Bounds{}
		return
	}

	tabH := min(t.effectiveTabHeight(), innerH)
	gap := nonNegFinite32(t.Spacing)
	barBounds := core.Bounds{
		Origin: core.Point{X: core.Points(innerX), Y: core.Points(innerY)},
		Size:   core.Size{Width: core.Points(innerW), Height: core.Points(tabH)},
	}
	t.tabBar.layout(barBounds, &th)

	contentY := innerY + tabH + gap
	contentH := max(0, innerH-tabH-gap)
	t.contentBounds = core.Bounds{
		Origin: core.Point{X: core.Points(innerX), Y: core.Points(contentY)},
		Size:   core.Size{Width: core.Points(innerW), Height: core.Points(contentH)},
	}

	cpadL := nonNegFinite32(float32(t.ContentPadding.Left))
	cpadR := nonNegFinite32(float32(t.ContentPadding.Right))
	cpadT := nonNegFinite32(float32(t.ContentPadding.Top))
	cpadB := nonNegFinite32(float32(t.ContentPadding.Bottom))
	pageBounds := core.Bounds{
		Origin: core.Point{X: core.Points(innerX + cpadL), Y: core.Points(contentY + cpadT)},
		Size: core.Size{
			Width:  core.Points(max(0, innerW-cpadL-cpadR)),
			Height: core.Points(max(0, contentH-cpadT-cpadB)),
		},
	}

	// Lay out every non-hidden tab page (inactive pages first, active page last) so
	// CheckScreen and screen readers/metrics inspect all tab pages cleanly while only the
	// active page participates in drawing, hit testing, and focus traversal.
	sel := t.effectiveSelected()
	for i := range t.Tabs {
		if i == sel {
			continue
		}
		ch := t.Tabs[i].Child
		if ch == nil {
			continue
		}
		if ch.spec().Hidden {
			zeroTreeBounds(ch)
			continue
		}
		ch.layout(pageBounds, &th)
	}
	if activeChild := t.Tabs[sel].Child; activeChild != nil {
		if activeChild.spec().Hidden {
			zeroTreeBounds(activeChild)
		} else {
			activeChild.layout(pageBounds, &th)
		}
	}
}

func (t *Tabs) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := t.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	if drawCustomFrame(d, b, state, t.DrawBackground, t.FrameDrawer, t.NineSlice, nil, nil) {
		return
	}
	if t.contentBounds.Size.Width <= 0 || t.contentBounds.Size.Height <= 0 {
		return
	}
	var baseRadius float32
	if theme != nil {
		baseRadius = theme.CornerRadius
	}
	radius := resolveRadius(t.CornerRadius, baseRadius)
	if t.Backdrop.Active() {
		drawBackdropSurface(d, theme, t.contentBounds, UniformCorners(radius), t.Backdrop, 1)
	}
	if t.Background == 0 && t.Border == 0 && !t.Backdrop.Active() && theme != nil {
		if box := theme.widgetStyle(StyleTypePanel, t.Variation, state).box; box != nil {
			box.drawWithState(d, t.contentBounds, state, theme)
			return
		}
	}
	cb := t.contentBounds
	shape := rectPath(float32(cb.Origin.X), float32(cb.Origin.Y), float32(cb.Size.Width), float32(cb.Size.Height), radius)

	bg := t.Background
	if bg == 0 && !t.Backdrop.Active() && theme != nil {
		bg = theme.PanelBackground
	}
	if bg != 0 && bg != core.Transparent {
		d.SetFillColor(bg).FillPath(shape, core.NonZero)
	}
	border := t.Border
	if border == 0 && theme != nil {
		border = theme.PanelBorder
	}
	if border != 0 && border != core.Transparent && theme != nil && theme.BorderWidth > 0 {
		d.SetStrokeColor(border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
	}
}

func attachTabsRoot(w Widget, r *Root) {
	if w == nil || w.spec().Hidden {
		return
	}
	if tb, ok := w.(*Tabs); ok {
		tb.attachedRoot = r
	}
	for _, c := range w.childWidgets() {
		attachTabsRoot(c, r)
	}
}

func findTabsFor(root, target Widget) *Tabs {
	if root == nil || target == nil || root.spec().Hidden {
		return nil
	}
	for _, c := range root.childWidgets() {
		if found := findTabsFor(c, target); found != nil {
			return found
		}
	}
	if tb, ok := root.(*Tabs); ok && !tb.Disabled && len(tb.Tabs) > 0 && widgetContainsTarget(tb, target) {
		return tb
	}
	return nil
}

func findFirstTabs(root Widget) *Tabs {
	if root == nil || root.spec().Hidden {
		return nil
	}
	if tb, ok := root.(*Tabs); ok && !tb.Disabled && len(tb.Tabs) > 0 {
		return tb
	}
	for _, c := range root.childWidgets() {
		if found := findFirstTabs(c); found != nil {
			return found
		}
	}
	return nil
}
