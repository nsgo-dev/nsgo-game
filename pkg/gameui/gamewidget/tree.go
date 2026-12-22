package gamewidget

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxTreeDepth               = 128
	defaultTreeIndent  float32 = 18
	defaultTreePrefW   float32 = 200
	defaultTreePrefH   float32 = 180
	treeDisclosureSize float32 = 14
)

// TreeItem is one node in a hierarchical Tree widget.
type TreeItem struct {
	ID       string
	Text     string
	Columns  []string
	Icon     core.ImageSource
	IconSrc  core.Bounds
	HasIcon  bool
	Expanded bool
	// Selectable controls whether this item can be selected; nil defaults to true.
	Selectable *bool
	Disabled   bool
	Children   []*TreeItem
	Data       any
}

// IsSelectable reports whether it is non-nil, enabled, and selectable.
func (it *TreeItem) IsSelectable() bool {
	if it == nil || it.Disabled {
		return false
	}
	if it.Selectable != nil && !*it.Selectable {
		return false
	}
	return true
}

type treeRow struct {
	item        *TreeItem
	parent      *TreeItem
	depth       int
	hasChildren bool
}

// Tree displays a collapsible hierarchical list of TreeItem nodes with disclosure triangles,
// optional icons and columns, vertical scrolling and clipping, cycle-safe traversal, and
// pointer, keyboard, and gamepad navigation.
type Tree struct {
	// Root is an optional single root node; set HideRoot to show only its children.
	Root *TreeItem
	// Items holds top-level nodes when Root is nil.
	Items            []*TreeItem
	HideRoot         bool
	ColumnTitles     []string
	ShowColumnTitles bool
	SelectedID       string
	// RowHeight overrides the per-row height in points (<= 0 derives from Theme.Font and TextScale).
	RowHeight float32
	// IndentWidth sets the horizontal indentation per tree depth in points (<= 0 defaults to 18).
	IndentWidth      float32
	Spacing          float32
	Padding          core.Edges
	ScrollbarVisible ScrollbarVisibility
	OnSelect         func(item *TreeItem)
	OnActivate       func(item *TreeItem)
	OnToggle         func(item *TreeItem, expanded bool)
	Disabled         bool
	// Variation names a Theme.Styles entry (extending StyleTypeList) that styles tree rows.
	Variation      string
	Font           core.Font
	Effects        text.TextEffects
	TextColor      core.Color
	Background     core.Color
	Border         core.Color
	CornerRadius   float32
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
	// ScrollbarVariation names a Theme.Styles entry that styles the scrollbar in place of the StyleTypeScrollbar style.
	ScrollbarVariation string

	bounds        core.Bounds
	viewport      core.Bounds
	scrollY       float32
	hoveredRowOne int // 1-based row index; 0 means none
	pressedRowOne int // 1-based row index; 0 means none
	pressedDis    bool
	focusedID     string
	focusedItem   *TreeItem
	selectedItem  *TreeItem
	theme         Theme
	hasTheme      bool
}

// NewTree returns a Tree initialized with top-level items.
func NewTree(items ...*TreeItem) *Tree {
	return &Tree{
		Items: items,
	}
}

// Bounds returns the tree's laid-out rectangle.
func (t *Tree) Bounds() core.Bounds               { return t.bounds }
func (t *Tree) widgetTransform() *Transform       { return &t.Transform }
func (t *Tree) widgetBackdrop() *BackdropEffect   { return t.Backdrop }
func (t *Tree) contextMenuFunc() func(core.Point) { return t.OnContextMenu }
func (t *Tree) focusOrder() int                   { return t.FocusOrder }

func (t *Tree) spec() layoutSpec {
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

func (t *Tree) focusable() bool         { return !t.Disabled && !t.Hidden }
func (t *Tree) childWidgets() []Widget  { return nil }
func (t *Tree) setBounds(r core.Bounds) { t.bounds = r }

func (t *Tree) resolvedTheme() Theme {
	if t.hasTheme {
		return t.theme
	}
	return DefaultTheme()
}

func (t *Tree) effectiveRowHeight(theme *Theme) float32 {
	if isPositiveFinite32(t.RowHeight) {
		return t.RowHeight
	}
	th := resolveTheme(theme)
	font := resolveFont(t.Font, th.styleFont(StyleTypeList, t.Variation), th.TextScale)
	return max(float32(font.Size)+10, 24)
}

func (t *Tree) effectiveIndent() float32 {
	if isPositiveFinite32(t.IndentWidth) {
		return t.IndentWidth
	}
	return defaultTreeIndent
}

func (t *Tree) headerHeight(theme *Theme) float32 {
	if !t.ShowColumnTitles || len(t.ColumnTitles) == 0 {
		return 0
	}
	return t.effectiveRowHeight(theme)
}

func (t *Tree) topLevelItems() []*TreeItem {
	if t.Root != nil {
		if t.HideRoot {
			return t.Root.Children
		}
		return []*TreeItem{t.Root}
	}
	return t.Items
}

func (t *Tree) visibleRows() []treeRow {
	roots := t.topLevelItems()
	if len(roots) == 0 {
		return nil
	}
	visited := make(map[*TreeItem]struct{})
	if t.Root != nil && t.HideRoot {
		visited[t.Root] = struct{}{}
	}
	var out []treeRow
	var walk func(items []*TreeItem, parent *TreeItem, depth int)
	walk = func(items []*TreeItem, parent *TreeItem, depth int) {
		if depth >= maxTreeDepth {
			return
		}
		for _, it := range items {
			if it == nil {
				continue
			}
			if _, seen := visited[it]; seen {
				continue
			}
			visited[it] = struct{}{}
			hasKids := false
			for _, ch := range it.Children {
				if ch != nil {
					if _, seen := visited[ch]; !seen {
						hasKids = true
						break
					}
				}
			}
			out = append(out, treeRow{
				item:        it,
				parent:      parent,
				depth:       depth,
				hasChildren: hasKids,
			})
			if hasKids && it.Expanded {
				walk(it.Children, it, depth+1)
			}
		}
	}
	walk(roots, nil, 0)
	return out
}

// VisibleItems returns the currently visible TreeItem nodes in deterministic pre-order, guarding against cycles.
func (t *Tree) VisibleItems() []*TreeItem {
	if t == nil {
		return nil
	}
	rows := t.visibleRows()
	out := make([]*TreeItem, len(rows))
	for i := range rows {
		out[i] = rows[i].item
	}
	return out
}

// FindByID searches the visible root scope (including collapsed branches, excluding a hidden Root) for the first item with id, guarding against cycles.
func (t *Tree) FindByID(id string) *TreeItem {
	if t == nil || id == "" {
		return nil
	}
	roots := t.topLevelItems()
	if len(roots) == 0 {
		return nil
	}
	visited := make(map[*TreeItem]struct{})
	if t.Root != nil && t.HideRoot {
		visited[t.Root] = struct{}{}
	}
	var walk func(items []*TreeItem, depth int) *TreeItem
	walk = func(items []*TreeItem, depth int) *TreeItem {
		if depth >= maxTreeDepth {
			return nil
		}
		for _, it := range items {
			if it == nil {
				continue
			}
			if _, seen := visited[it]; seen {
				continue
			}
			visited[it] = struct{}{}
			if it.ID == id {
				return it
			}
			if found := walk(it.Children, depth+1); found != nil {
				return found
			}
		}
		return nil
	}
	return walk(roots, 0)
}

func (t *Tree) hasExpandableChildren(it *TreeItem) bool {
	if it == nil || len(it.Children) == 0 {
		return false
	}
	for _, ch := range it.Children {
		if ch == nil || ch == it {
			continue
		}
		if t.Root != nil && t.HideRoot && ch == t.Root {
			continue
		}
		return true
	}
	return false
}

// SelectedItem returns the currently selected TreeItem, or nil if none is selected or found.
func (t *Tree) SelectedItem() *TreeItem {
	if t == nil {
		return nil
	}
	if t.SelectedID != "" {
		return t.FindByID(t.SelectedID)
	}
	if t.selectedItem != nil && t.selectedItem.ID == "" {
		return t.selectedItem
	}
	return nil
}

// Select selects the item with id if it exists and is selectable, scrolling it into view and invoking OnSelect on change.
func (t *Tree) Select(id string) bool {
	if t == nil || t.Disabled {
		return false
	}
	if id == "" {
		if t.SelectedID == "" && t.selectedItem == nil {
			return false
		}
		t.SelectedID = ""
		t.selectedItem = nil
		if t.OnSelect != nil {
			t.OnSelect(nil)
		}
		return true
	}
	item := t.FindByID(id)
	if item == nil || !item.IsSelectable() {
		return false
	}
	changed := t.SelectedID != item.ID || t.selectedItem != item
	t.SelectedID = item.ID
	t.selectedItem = item
	t.focusedID = item.ID
	t.focusedItem = item
	t.ensureIDVisible(item.ID)
	if changed && t.OnSelect != nil {
		t.OnSelect(item)
	}
	return true
}

// SetExpanded expands or collapses the item with id if it has expandable children, clamping scroll and invoking OnToggle on change.
func (t *Tree) SetExpanded(id string, expanded bool) bool {
	if t == nil || t.Disabled || id == "" {
		return false
	}
	item := t.FindByID(id)
	if item == nil || item.Disabled || !t.hasExpandableChildren(item) {
		return false
	}
	if item.Expanded == expanded {
		return false
	}
	item.Expanded = expanded
	t.clampScroll()
	if t.OnToggle != nil {
		t.OnToggle(item, expanded)
	}
	return true
}

// ToggleExpanded flips the expanded state of the item with id.
func (t *Tree) ToggleExpanded(id string) bool {
	if t == nil || id == "" {
		return false
	}
	item := t.FindByID(id)
	if item == nil {
		return false
	}
	return t.SetExpanded(id, !item.Expanded)
}

// ExpandAll expands every non-disabled branch in the tree (cycle-safe).
func (t *Tree) ExpandAll() { t.setAllExpanded(true) }

// CollapseAll collapses every branch in the tree (cycle-safe).
func (t *Tree) CollapseAll() { t.setAllExpanded(false) }

func (t *Tree) setAllExpanded(expanded bool) {
	if t == nil {
		return
	}
	visited := make(map[*TreeItem]struct{})
	var walk func(items []*TreeItem, depth int)
	walk = func(items []*TreeItem, depth int) {
		if depth >= maxTreeDepth {
			return
		}
		for _, it := range items {
			if it == nil {
				continue
			}
			if _, seen := visited[it]; seen {
				continue
			}
			visited[it] = struct{}{}
			if len(it.Children) > 0 && !it.Disabled {
				it.Expanded = expanded
			}
			walk(it.Children, depth+1)
		}
	}
	if t.Root != nil {
		walk([]*TreeItem{t.Root}, 0)
	} else {
		walk(t.Items, 0)
	}
	t.clampScroll()
}

func (t *Tree) contentHeight(rowCount int, theme *Theme) float32 {
	if rowCount <= 0 {
		return 0
	}
	rh := t.effectiveRowHeight(theme)
	sp := nonNegFinite32(t.Spacing)
	return float32(float32(rowCount)*rh) + float32(float32(rowCount-1)*sp)
}

// MaxScroll returns the maximum vertical scroll offset in virtual points.
func (t *Tree) MaxScroll() float32 {
	if t == nil || t.viewport.Size.Height <= 0 {
		return 0
	}
	th := t.resolvedTheme()
	rows := t.visibleRows()
	ch := t.contentHeight(len(rows), &th)
	return max(0, ch-float32(t.viewport.Size.Height))
}

// ScrollOffset returns the current vertical scroll offset in virtual points.
func (t *Tree) ScrollOffset() float32 {
	if t == nil {
		return 0
	}
	return t.scrollY
}

// SetScrollOffset sets the vertical scroll offset clamped into [0, MaxScroll()].
func (t *Tree) SetScrollOffset(y float32) {
	if t == nil {
		return
	}
	if !isFinite32(y) {
		y = 0
	}
	t.scrollY = clampf(y, 0, t.MaxScroll())
}

func (t *Tree) clampScroll() {
	t.scrollY = clampf(t.scrollY, 0, t.MaxScroll())
}

func (t *Tree) ensureRowVisible(index int) {
	if index < 0 || t.viewport.Size.Height <= 0 {
		return
	}
	th := t.resolvedTheme()
	rh := t.effectiveRowHeight(&th)
	sp := nonNegFinite32(t.Spacing)
	top := float32(float32(index) * (rh + sp))
	bot := top + rh
	vh := float32(t.viewport.Size.Height)
	if top < t.scrollY {
		t.scrollY = top
	} else if bot > t.scrollY+vh {
		t.scrollY = bot - vh
	}
	t.clampScroll()
}

func (t *Tree) ensureIDVisible(id string) {
	if id == "" {
		return
	}
	rows := t.visibleRows()
	for i, r := range rows {
		if r.item.ID == id {
			t.ensureRowVisible(i)
			return
		}
	}
}

// RowBounds returns the laid-out rectangle of visible row index in canvas coordinates.
func (t *Tree) RowBounds(index int) core.Bounds {
	if t == nil || index < 0 {
		return core.Bounds{}
	}
	rows := t.visibleRows()
	if index >= len(rows) || t.viewport.Size.Width <= 0 {
		return core.Bounds{}
	}
	th := t.resolvedTheme()
	rh := t.effectiveRowHeight(&th)
	sp := nonNegFinite32(t.Spacing)
	y := float32(t.viewport.Origin.Y) + float32(float32(index)*(rh+sp)) - t.scrollY
	return core.Bounds{
		Origin: core.Point{X: t.viewport.Origin.X, Y: core.Points(y)},
		Size:   core.Size{Width: t.viewport.Size.Width, Height: core.Points(rh)},
	}
}

// DisclosureBounds returns the disclosure triangle hit rectangle for visible row index, or zero bounds if it has no children.
func (t *Tree) DisclosureBounds(index int) core.Bounds {
	if t == nil || index < 0 {
		return core.Bounds{}
	}
	rows := t.visibleRows()
	if index >= len(rows) || !rows[index].hasChildren {
		return core.Bounds{}
	}
	rb := t.RowBounds(index)
	if rb.Size.Width <= 0 || rb.Size.Height <= 0 {
		return core.Bounds{}
	}
	indent := t.effectiveIndent()
	dx := float32(rb.Origin.X) + 4 + float32(float32(rows[index].depth)*indent)
	size := min(treeDisclosureSize+4, float32(rb.Size.Height))
	dy := float32(rb.Origin.Y) + float32((float32(rb.Size.Height)-size)/2)
	return core.Bounds{
		Origin: core.Point{X: core.Points(dx), Y: core.Points(dy)},
		Size:   core.Size{Width: core.Points(size), Height: core.Points(size)},
	}
}

func (t *Tree) rowIndexAt(p core.Point) (idx int, onDisclosure bool) {
	if t == nil || !t.viewport.Contains(p) {
		return -1, false
	}
	rows := t.visibleRows()
	if len(rows) == 0 {
		return -1, false
	}
	th := t.resolvedTheme()
	rh := t.effectiveRowHeight(&th)
	sp := nonNegFinite32(t.Spacing)
	stride := rh + sp
	if stride <= 0 {
		return -1, false
	}
	relY := float32(p.Y) - float32(t.viewport.Origin.Y) + t.scrollY
	if relY < 0 {
		return -1, false
	}
	i := int(relY / stride)
	if i < 0 || i >= len(rows) {
		return -1, false
	}
	if relY-float32(float32(i)*stride) > rh {
		return -1, false
	}
	if rows[i].hasChildren {
		db := t.DisclosureBounds(i)
		if db.Contains(p) {
			return i, true
		}
	}
	return i, false
}

// ItemAt returns the visible TreeItem under point p and whether p hit its disclosure toggle.
func (t *Tree) ItemAt(p core.Point) (*TreeItem, bool) {
	idx, disc := t.rowIndexAt(p)
	if idx < 0 {
		return nil, false
	}
	rows := t.visibleRows()
	if idx >= len(rows) {
		return nil, false
	}
	return rows[idx].item, disc
}

// OnWheel scrolls the tree vertically according to ev.Delta.Y.
func (t *Tree) OnWheel(ev core.WheelEvent) bool {
	if t == nil || t.Disabled || t.Hidden {
		return false
	}
	dy := float32(ev.Delta.Y)
	if !isFinite32(dy) || dy == 0 {
		return false
	}
	maxS := t.MaxScroll()
	if maxS <= 0 {
		return false
	}
	prev := t.scrollY
	t.scrollY = clampf(t.scrollY-dy, 0, maxS)
	return t.scrollY != prev
}

func (t *Tree) activeRowIndex(rows []treeRow) int {
	if len(rows) == 0 {
		return -1
	}
	if t.focusedItem != nil {
		for i, r := range rows {
			if r.item == t.focusedItem {
				return i
			}
		}
	}
	if t.focusedID != "" {
		for i, r := range rows {
			if r.item.ID == t.focusedID {
				return i
			}
		}
	}
	if t.SelectedID != "" {
		for i, r := range rows {
			if r.item.ID == t.SelectedID {
				return i
			}
		}
	}
	if t.selectedItem != nil {
		for i, r := range rows {
			if r.item == t.selectedItem {
				return i
			}
		}
	}
	return -1
}

func (t *Tree) focusRow(rows []treeRow, idx int) bool {
	if idx < 0 || idx >= len(rows) {
		return false
	}
	it := rows[idx].item
	t.focusedID = it.ID
	t.focusedItem = it
	t.ensureRowVisible(idx)
	if it.IsSelectable() {
		changed := t.selectedItem != it || t.SelectedID != it.ID
		t.SelectedID = it.ID
		t.selectedItem = it
		if changed && t.OnSelect != nil {
			t.OnSelect(it)
		}
	}
	return true
}

func (t *Tree) setHoveredRow(idx int) {
	if idx < 0 {
		t.hoveredRowOne = 0
		return
	}
	t.hoveredRowOne = idx + 1
}

func (t *Tree) clearPressedRow() {
	t.pressedRowOne = 0
	t.pressedDis = false
}

func (t *Tree) handlePointerDown(local core.Point) {
	idx, disc := t.rowIndexAt(local)
	t.setHoveredRow(idx)
	if idx < 0 {
		t.pressedRowOne = 0
	} else {
		t.pressedRowOne = idx + 1
	}
	t.pressedDis = disc
}

func (t *Tree) handlePointerUp(local core.Point) {
	pressedIdx, pressedDis := t.pressedRowOne-1, t.pressedDis
	t.pressedRowOne = 0
	t.pressedDis = false
	if t.Disabled || pressedIdx < 0 {
		return
	}
	idx, disc := t.rowIndexAt(local)
	if idx != pressedIdx {
		return
	}
	rows := t.visibleRows()
	if idx < 0 || idx >= len(rows) {
		return
	}
	row := rows[idx]
	if row.item.Disabled {
		return
	}
	if pressedDis && disc && row.hasChildren {
		t.toggleRowItem(row.item)
		return
	}
	if row.item.IsSelectable() {
		t.focusRow(rows, idx)
		return
	}
	if row.hasChildren {
		t.toggleRowItem(row.item)
	}
}

func (t *Tree) toggleRowItem(it *TreeItem) bool {
	if it == nil || it.Disabled || !t.hasExpandableChildren(it) {
		return false
	}
	it.Expanded = !it.Expanded
	t.clampScroll()
	if t.OnToggle != nil {
		t.OnToggle(it, it.Expanded)
	}
	return true
}

func (t *Tree) stepFocus(dx, dy int) bool {
	if t.Disabled || t.Hidden {
		return false
	}
	rows := t.visibleRows()
	if len(rows) == 0 {
		return false
	}
	cur := t.activeRowIndex(rows)
	if dy != 0 {
		step := 1
		if dy < 0 {
			step = -1
		}
		if cur < 0 {
			if step > 0 {
				return t.stepToNextEnabled(rows, -1, 1)
			}
			return t.stepToNextEnabled(rows, len(rows), -1)
		}
		return t.stepToNextEnabled(rows, cur, step)
	}
	if dx > 0 {
		if cur < 0 {
			return t.stepToNextEnabled(rows, -1, 1)
		}
		row := rows[cur]
		if row.hasChildren && !row.item.Disabled {
			if !row.item.Expanded {
				t.toggleRowItem(row.item)
				return true
			}
			// Already expanded: step to first child.
			if cur+1 < len(rows) && rows[cur+1].parent == row.item {
				return t.stepToNextEnabled(rows, cur, 1)
			}
		}
		return false
	}
	if dx < 0 {
		if cur < 0 {
			return false
		}
		row := rows[cur]
		if row.hasChildren && row.item.Expanded && !row.item.Disabled {
			t.toggleRowItem(row.item)
			return true
		}
		if row.parent != nil {
			for i := cur - 1; i >= 0; i-- {
				if rows[i].item == row.parent && !rows[i].item.Disabled {
					return t.focusRow(rows, i)
				}
			}
		}
		return false
	}
	return false
}

func (t *Tree) stepToNextEnabled(rows []treeRow, from, dir int) bool {
	for i := from + dir; i >= 0 && i < len(rows); i += dir {
		if !rows[i].item.Disabled && (rows[i].item.IsSelectable() || rows[i].hasChildren) {
			return t.focusRow(rows, i)
		}
	}
	return false
}

func (t *Tree) activateFocused() bool {
	if t.Disabled || t.Hidden {
		return false
	}
	rows := t.visibleRows()
	if len(rows) == 0 {
		return false
	}
	cur := t.activeRowIndex(rows)
	if cur < 0 {
		if !t.stepToNextEnabled(rows, -1, 1) {
			return false
		}
		cur = t.activeRowIndex(rows)
	}
	if cur < 0 || cur >= len(rows) {
		return false
	}
	row := rows[cur]
	if row.item.Disabled {
		return false
	}
	if !row.item.IsSelectable() && row.hasChildren {
		return t.toggleRowItem(row.item)
	}
	if t.OnActivate != nil {
		t.OnActivate(row.item)
		return true
	}
	if row.hasChildren {
		return t.toggleRowItem(row.item)
	}
	return t.focusRow(rows, cur)
}

func (t *Tree) jumpEdge(end bool) bool {
	rows := t.visibleRows()
	if len(rows) == 0 {
		return false
	}
	if end {
		return t.stepToNextEnabled(rows, len(rows), -1)
	}
	return t.stepToNextEnabled(rows, -1, 1)
}

func (t *Tree) pageStep(dir int) bool {
	rows := t.visibleRows()
	if len(rows) == 0 {
		return false
	}
	th := t.resolvedTheme()
	rh := max(1, t.effectiveRowHeight(&th)+nonNegFinite32(t.Spacing))
	pageRows := max(1, int(float32(t.viewport.Size.Height)/rh))
	cur := t.activeRowIndex(rows)
	if cur < 0 {
		cur = 0
	}
	target := cur + dir*pageRows
	if target < 0 {
		target = 0
	}
	if target >= len(rows) {
		target = len(rows) - 1
	}
	if !rows[target].item.Disabled && (rows[target].item.IsSelectable() || rows[target].hasChildren) {
		return t.focusRow(rows, target)
	}
	if t.stepToNextEnabled(rows, target, dir) {
		return true
	}
	return t.stepToNextEnabled(rows, target, -dir)
}

func (t *Tree) measure(theme *Theme) core.Size {
	th := resolveTheme(theme)
	font := resolveFont(t.Font, th.styleFont(StyleTypeList, t.Variation), th.TextScale)
	padL, padR, padT, padB := t.effectivePadding(&th)
	rows := t.visibleRows()
	indent := t.effectiveIndent()
	maxW := defaultTreePrefW - padL - padR
	for _, r := range rows {
		tw, _ := measureText(r.item.Text, font, &th)
		rowW := 8 + float32(float32(r.depth)*indent) + treeDisclosureSize + 6 + tw
		if r.item.HasIcon {
			rowW += float32(font.Size) + 6
		}
		for _, col := range r.item.Columns {
			cw, _ := measureText(col, font, &th)
			rowW += cw + 16
		}
		if rowW > maxW {
			maxW = rowW
		}
	}
	prefH := t.headerHeight(&th) + t.contentHeight(len(rows), &th) + padT + padB
	if prefH < 48 {
		prefH = defaultTreePrefH
	}
	if prefH > defaultTreePrefH*2 {
		prefH = defaultTreePrefH * 2
	}
	return applySizeConstraints(maxW+padL+padR, prefH, t.spec())
}

func (t *Tree) effectivePadding(th *Theme) (l, r, top, b float32) {
	if t.Padding != (core.Edges{}) {
		return nonNegFinite32(float32(t.Padding.Left)),
			nonNegFinite32(float32(t.Padding.Right)),
			nonNegFinite32(float32(t.Padding.Top)),
			nonNegFinite32(float32(t.Padding.Bottom))
	}
	p := float32(4)
	if th != nil {
		p = max(th.Padding*0.5, 4)
	}
	return p, p, p, p
}

func (t *Tree) layout(bounds core.Bounds, theme *Theme) {
	t.bounds = bounds
	if theme != nil {
		t.theme = *theme
		t.hasTheme = true
	}
	th := resolveTheme(theme)
	bx, by, bw, bh := sanitizeBounds(bounds)
	padL, padR, padT, padB := t.effectivePadding(&th)
	hdrH := t.headerHeight(&th)
	vpX := bx + padL
	vpY := by + padT + hdrH
	vpW := max(0, bw-padL-padR)
	vpH := max(0, bh-padT-padB-hdrH)
	t.viewport = core.Bounds{
		Origin: core.Point{X: core.Points(vpX), Y: core.Points(vpY)},
		Size:   core.Size{Width: core.Points(vpW), Height: core.Points(vpH)},
	}
	t.clampScroll()
}

func (t *Tree) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	th := resolveTheme(theme)
	theme = &th
	b := t.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	x, y := float32(b.Origin.X), float32(b.Origin.Y)
	radius := resolveRadius(t.CornerRadius, theme.CornerRadius)
	if t.Backdrop.Active() {
		drawBackdropSurface(d, theme, b, UniformCorners(radius), t.Backdrop, 1)
	}
	if !drawCustomFrame(d, b, state, t.DrawBackground, t.FrameDrawer, t.NineSlice, nil, nil) {
		var panelBox *StyleBox
		if t.Background == 0 && !t.Backdrop.Active() {
			panelBox = theme.widgetStyle(StyleTypePanel, "", state).box
		}
		if !drawStyledFrame(d, b, state, theme, panelBox, theme.PanelFrame, theme.FrameDrawer) {
			bg := t.Background
			if bg == 0 {
				bg = theme.PanelBackground
			}
			border := t.Border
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

	font := resolveFont(t.Font, theme.styleFont(StyleTypeList, t.Variation), theme.TextScale)
	padL, padR, padT, _ := t.effectivePadding(theme)
	hdrH := t.headerHeight(theme)
	if hdrH > 0 {
		hx := x + padL
		hy := y + padT
		hw := max(0, w-padL-padR)
		d.Save()
		d.ClipPath(rectPath(x, y, w, h, radius), core.NonZero)
		d.SetFillColor(theme.Background).FillPath(rectPath(hx, hy, hw, hdrH, 0), core.NonZero)
		colCount := len(t.ColumnTitles)
		colW := hw / float32(colCount)
		for ci, title := range t.ColumnTitles {
			drawText(d, t.TextDrawer, theme, TextDrawParams{
				Text:     title,
				X:        hx + float32(float32(ci)*colW) + 6,
				Y:        hy + float32(hdrH/2),
				Font:     font,
				Color:    theme.MutedText,
				Effects:  resolveTextEffects(t.Effects, theme.TextEffects),
				Align:    core.TextAlignStart,
				Baseline: core.BaselineMiddle,
				Bounds:   b,
			})
		}
		d.Restore()
	}

	vp := t.viewport
	vpX, vpY := float32(vp.Origin.X), float32(vp.Origin.Y)
	vpW, vpH := float32(vp.Size.Width), float32(vp.Size.Height)
	if vpW <= 0 || vpH <= 0 {
		return
	}

	rows := t.visibleRows()
	rh := t.effectiveRowHeight(theme)
	sp := nonNegFinite32(t.Spacing)
	stride := rh + sp
	indent := t.effectiveIndent()
	rowRadius := min(radius*0.6, rh/3)

	d.Save()
	d.ClipPath(rectPath(vpX, vpY, vpW, vpH, max(0, radius-2)), core.NonZero)

	firstIdx := 0
	if stride > 0 && t.scrollY > 0 {
		firstIdx = max(0, int(math.Floor(float64(t.scrollY/stride))))
	}
	for i := firstIdx; i < len(rows); i++ {
		ry := vpY + float32(float32(i)*stride) - t.scrollY
		if ry > vpY+vpH {
			break
		}
		if ry+rh < vpY {
			continue
		}
		row := rows[i]
		it := row.item
		rowRect := core.Bounds{
			Origin: core.Point{X: core.Points(vpX), Y: core.Points(ry)},
			Size:   core.Size{Width: core.Points(vpW), Height: core.Points(rh)},
		}
		selected := (t.SelectedID != "" && it.ID == t.SelectedID) || (t.SelectedID == "" && t.selectedItem == it)
		focused := selected || (t.focusedItem == it) || (t.focusedID != "" && it.ID == t.focusedID)
		rowState := WidgetState{
			Hovered:  !state.Disabled && !it.Disabled && t.hoveredRowOne == i+1,
			Pressed:  !state.Disabled && !it.Disabled && (selected || t.pressedRowOne == i+1),
			Focused:  state.Focused && focused,
			Disabled: state.Disabled || it.Disabled,
		}
		rowStyle := theme.widgetStyle(StyleTypeList, t.Variation, rowState)
		if rowStyle.box != nil {
			rowStyle.box.drawWithState(d, rowRect, rowState, theme)
		} else {
			var fill core.Color
			switch {
			case selected && !rowState.Disabled:
				fill = theme.Accent
			case rowState.Hovered:
				fill = theme.Hover
			}
			if visibleColor(fill) {
				d.SetFillColor(fill).FillPath(rectPath(vpX, ry, vpW, rh, rowRadius), core.NonZero)
			}
		}

		tc := theme.Text
		if rowState.Disabled {
			tc = theme.DisabledText
		} else if rowStyle.textColor != 0 {
			tc = rowStyle.textColor
		} else if t.TextColor != 0 {
			tc = t.TextColor
		}

		cx := vpX + 4 + float32(float32(row.depth)*indent)
		cy := ry + float32(rh/2)

		if row.hasChildren {
			triX := cx + treeDisclosureSize/2
			triR := float32(4)
			tri := new(core.Path)
			if it.Expanded {
				tri.MoveTo(triX-triR, cy-triR*0.6).
					LineTo(triX+triR, cy-triR*0.6).
					LineTo(triX, cy+triR*0.7).
					ClosePath()
			} else {
				tri.MoveTo(triX-triR*0.6, cy-triR).
					LineTo(triX+triR*0.7, cy).
					LineTo(triX-triR*0.6, cy+triR).
					ClosePath()
			}
			d.SetFillColor(tc).FillPath(tri, core.NonZero)
		}
		cx += treeDisclosureSize + 4

		if it.HasIcon {
			iconSz := min(float32(font.Size)*1.1, max(10, rh-6))
			iy := cy - float32(iconSz/2)
			if it.IconSrc.Size.Width > 0 && it.IconSrc.Size.Height > 0 {
				d.DrawImageFrom(
					it.Icon,
					float32(it.IconSrc.Origin.X), float32(it.IconSrc.Origin.Y),
					float32(it.IconSrc.Size.Width), float32(it.IconSrc.Size.Height),
					cx, iy, iconSz, iconSz,
				)
			} else {
				d.DrawImageIn(it.Icon, cx, iy, iconSz, iconSz)
			}
			cx += iconSz + 6
		}

		drawText(d, t.TextDrawer, theme, TextDrawParams{
			Text:     it.Text,
			X:        cx + float32(rowStyle.offset.X),
			Y:        cy + float32(rowStyle.offset.Y),
			Font:     font,
			Color:    tc,
			Effects:  resolveTextEffects(t.Effects, theme.TextEffects),
			Align:    core.TextAlignStart,
			Baseline: core.BaselineMiddle,
			Bounds:   rowRect,
		})

		if len(it.Columns) > 0 {
			totalCols := len(it.Columns) + 1
			if len(t.ColumnTitles) > totalCols {
				totalCols = len(t.ColumnTitles)
			}
			colW := vpW / float32(totalCols)
			for ci, colText := range it.Columns {
				if colText == "" {
					continue
				}
				colX := vpX + float32(float32(ci+1)*colW) + 6
				drawText(d, t.TextDrawer, theme, TextDrawParams{
					Text:     colText,
					X:        colX + float32(rowStyle.offset.X),
					Y:        cy + float32(rowStyle.offset.Y),
					Font:     font,
					Color:    tc,
					Effects:  resolveTextEffects(t.Effects, theme.TextEffects),
					Align:    core.TextAlignStart,
					Baseline: core.BaselineMiddle,
					Bounds:   rowRect,
				})
			}
		}
	}

	// Scrollbar indicator.
	maxS := t.MaxScroll()
	showBar := t.ScrollbarVisible == ScrollbarAlways || (t.ScrollbarVisible == ScrollbarAuto && maxS > 0)
	if showBar && vpH > 4 {
		ch := max(vpH, t.contentHeight(len(rows), theme))
		thumbH := clampf(vpH*(vpH/ch), scrollbarMinThumb, vpH)
		var thumbY float32
		if maxS > 0 {
			thumbY = (vpH - thumbH) * (t.scrollY / maxS)
		}
		sbX := vpX + vpW - scrollbarThickness - scrollbarInset
		barState := WidgetState{Hovered: state.Hovered, Disabled: state.Disabled}
		drawPart(d, theme.partBox(StyleTypeScrollbar, t.ScrollbarVariation, StylePartTrack, barState), sbX, vpY, scrollbarThickness, vpH, barState, theme)
		if !drawPart(d, theme.partBox(StyleTypeScrollbar, t.ScrollbarVariation, StylePartThumb, barState), sbX, vpY+thumbY, scrollbarThickness, thumbH, barState, theme) {
			d.SetFillColor(theme.MutedText).FillPath(
				rectPath(sbX, vpY+thumbY, scrollbarThickness, thumbH, scrollbarThickness/2),
				core.NonZero,
			)
		}
	}

	d.Restore()

	if state.Focused && !state.Disabled {
		if focusBox := theme.widgetStyle(StyleTypeList, t.Variation, state).focusBox; focusBox != nil {
			focusBox.drawWithState(d, b, state, theme)
		} else {
			drawFocusRing(d, b, radius, theme)
		}
	}
}
