package gamewidget

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/progression"
	"github.com/nsgo-dev/nsgo/core"
)

// LevelState represents the player-facing progression state of an item in LevelSelect.
type LevelState uint8

const (
	// LevelLocked marks a level whose unlock requirements are not yet satisfied.
	LevelLocked LevelState = iota
	// LevelCurrent marks an unlocked level that has not yet been completed (the next playable target).
	LevelCurrent
	// LevelDone marks a completed level with earned stars.
	LevelDone
)

// String returns "locked", "current", or "done".
func (s LevelState) String() string {
	switch s {
	case LevelLocked:
		return "locked"
	case LevelCurrent:
		return "current"
	case LevelDone:
		return "done"
	default:
		return "unknown"
	}
}

// LevelSelectItem describes one entry rendered by LevelSelect.
type LevelSelectItem struct {
	// ID is the stable level ID.
	ID string
	// Number is the short label shown prominently on the tile (defaults to 1-based index when empty).
	Number string
	// Title is the display name shown beneath Number.
	Title string
	// State is LevelLocked, LevelCurrent, or LevelDone.
	State LevelState
	// Stars is the number of stars earned (0..MaxStars).
	Stars int
	// MaxStars is the maximum stars for the level (<= 0 defaults to 3).
	MaxStars int
	// BestText optionally displays the player's best metric result (such as "3 moves" or "4,500").
	BestText string
}

// LevelSelectItems builds LevelSelectItem entries for packID in m using progress, ctx, and locale.
// It marks locked levels as LevelLocked, completed levels (Stars > 0) as LevelDone, and unlocked unplayed levels as LevelCurrent.
func LevelSelectItems(m progression.Manifest, packID string, p progression.Progress, ctx progression.UnlockContext, locale string) []LevelSelectItem {
	pack, ok := m.Pack(packID)
	if !ok {
		return nil
	}
	items := make([]LevelSelectItem, len(pack.Levels))
	for i, lvl := range pack.Levels {
		stars := p.Stars(lvl.ID)
		unlocked := p.UnlockedWith(m, lvl.ID, ctx)
		state := LevelLocked
		if unlocked {
			if stars > 0 {
				state = LevelDone
			} else {
				state = LevelCurrent
			}
		}
		bestText := ""
		if best, hasBest := p.Best(lvl.ID); hasBest && best.Value != nil {
			if lvl.Stars != nil && lvl.Stars.Metric != "" {
				bestText = fmt.Sprintf("%g %s", *best.Value, lvl.Stars.Metric)
			} else {
				bestText = fmt.Sprintf("%g", *best.Value)
			}
		}
		items[i] = LevelSelectItem{
			ID:       lvl.ID,
			Number:   fmt.Sprint(i + 1),
			Title:    lvl.LocalizedName(locale),
			State:    state,
			Stars:    stars,
			MaxStars: 3,
			BestText: bestText,
		}
	}
	return items
}

const (
	defaultLevelTileWidth  float32 = 148
	defaultLevelTileHeight float32 = 104
	defaultLevelListWidth  float32 = 280
	defaultLevelListHeight float32 = 84
	defaultLevelSpacing    float32 = 12
)

var (
	levelColorLockedBg     = core.RGB(0x141b29)
	levelColorLockedBorder = core.RGB(0x334155)
	levelColorLockedText   = core.RGB(0x64748b)

	levelColorCurrentBg     = core.RGB(0x1e3a5f)
	levelColorCurrentBorder = core.RGB(0x38bdf8)
	levelColorCurrentText   = core.RGB(0xf8fafc)

	levelColorDoneBg     = core.RGB(0x172a45)
	levelColorDoneBorder = core.RGB(0x34d399)
	levelColorDoneText   = core.RGB(0xf8fafc)

	levelColorSelectedBorder = core.RGB(0xfbbf24)
	levelColorStarFilled     = core.RGB(0xfde047)
	levelColorStarEmpty      = core.RGB(0x475569)
)

// LevelSelect is a virtualized level-select grid or scrolling map built on ScrollList.
// Each item displays a locked, current, or done state along with earned stars, and
// JumpToCurrent scrolls directly to the next unplayed unlocked level.
type LevelSelect struct {
	// Items lists the levels to display in order.
	Items []LevelSelectItem
	// Direction selects Vertical (default) or Horizontal scrolling.
	Direction ScrollDirection
	// Columns is the number of items per row (in Vertical mode) or rows per column (in Horizontal mode); <= 0 defaults to 1.
	Columns int
	// ItemWidth and ItemHeight set each tile's size in virtual points (<= 0 uses defaults).
	ItemWidth  float32
	ItemHeight float32
	// Spacing is the gap between adjacent tiles in virtual points (0 uses a 12pt default; < 0 uses 0).
	Spacing float32
	// Padding insets the scrollable viewport inside LevelSelect's bounds.
	Padding core.Edges
	// Overscan is the number of extra lines kept materialized outside the viewport.
	Overscan int
	// Selected is the currently selected item index (-1 for none).
	Selected int
	// Disabled prevents scrolling and item activation.
	Disabled bool

	// LockedText, CurrentText, and DoneText override the status badges shown on locked, current, and done tiles.
	LockedText  string
	CurrentText string
	DoneText    string

	// Optional visual overrides; zero values use built-in high-contrast defaults.
	LockedColor    core.Color
	CurrentBorder  core.Color
	DoneBorder     core.Color
	StarColor      core.Color
	EmptyStarColor core.Color

	// OnSelect is called when an unlocked (LevelCurrent or LevelDone) item is tapped or activated.
	// Locked items never invoke OnSelect.
	OnSelect func(item LevelSelectItem, index int)

	// NewItem and BindItem optionally replace the built-in tile template while keeping ScrollList virtualization.
	NewItem  func() Widget
	BindItem func(w Widget, item LevelSelectItem, index int)

	FocusOrder     int
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Nav            NavOverrides
	Background     core.Color
	Border         core.Color
	CornerRadius   float32
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds      core.Bounds
	list        *ScrollList
	hasSelected bool
}

// Bounds returns the widget's laid-out rectangle.
func (l *LevelSelect) Bounds() core.Bounds               { return l.bounds }
func (l *LevelSelect) widgetTransform() *Transform       { return &l.Transform }
func (l *LevelSelect) contextMenuFunc() func(core.Point) { return l.OnContextMenu }

// ChildWidgets returns the underlying virtualized ScrollList.
func (l *LevelSelect) ChildWidgets() []Widget {
	return []Widget{l.ensureList()}
}

func (l *LevelSelect) spec() layoutSpec {
	return layoutSpec{
		Width:     l.Width,
		Height:    l.Height,
		MinWidth:  l.MinWidth,
		MinHeight: l.MinHeight,
		Flex:      l.Flex,
		Align:     l.Align,
		Hidden:    l.Hidden,
	}
}

func (l *LevelSelect) focusable() bool         { return false }
func (l *LevelSelect) childWidgets() []Widget  { return []Widget{l.ensureList()} }
func (l *LevelSelect) setBounds(r core.Bounds) { l.bounds = r }

// ScrollList returns the underlying virtualized ScrollList widget.
func (l *LevelSelect) ScrollList() *ScrollList {
	return l.ensureList()
}

// SetItems replaces the displayed level items and refreshes the virtualized list.
func (l *LevelSelect) SetItems(items []LevelSelectItem) {
	l.Items = append([]LevelSelectItem(nil), items...)
	if l.Selected >= len(l.Items) {
		l.Selected = -1
		l.hasSelected = false
	}
	l.syncListConfig()
	l.ensureList().Refresh()
}

// SetPack populates Items from packID in m using progress, ctx, and locale, returning false if packID does not exist.
func (l *LevelSelect) SetPack(m progression.Manifest, packID string, p progression.Progress, ctx progression.UnlockContext, locale string) bool {
	items := LevelSelectItems(m, packID, p, ctx, locale)
	if items == nil {
		return false
	}
	l.SetItems(items)
	return true
}

// Refresh rebinds all materialized item tiles after Items or state changes.
func (l *LevelSelect) Refresh() {
	l.syncListConfig()
	l.ensureList().Refresh()
}

// CurrentIndex returns the index of the first LevelCurrent item, or -1 if none exists.
func (l *LevelSelect) CurrentIndex() int {
	for i := range l.Items {
		if l.Items[i].State == LevelCurrent {
			return i
		}
	}
	return -1
}

// JumpToCurrent scrolls to the first LevelCurrent item (next unplayed unlocked level) and returns whether one existed.
// Optional align overrides ScrollNearest.
func (l *LevelSelect) JumpToCurrent(align ...ScrollAlign) bool {
	idx := l.CurrentIndex()
	if idx < 0 {
		return false
	}
	a := ScrollNearest
	if len(align) > 0 {
		a = align[0]
	}
	l.syncListConfig()
	sl := l.ensureList()
	sl.SetFocusedIndex(idx)
	sl.ScrollTo(idx, a)
	return true
}

// ScrollTo scrolls to item index with align.
func (l *LevelSelect) ScrollTo(index int, align ScrollAlign) {
	l.syncListConfig()
	l.ensureList().ScrollTo(index, align)
}

// Select activates item index if it is unlocked, returning true if OnSelect was eligible and triggered.
func (l *LevelSelect) Select(index int) bool {
	if l.Disabled || index < 0 || index >= len(l.Items) {
		return false
	}
	if l.Items[index].State == LevelLocked {
		return false
	}
	l.syncListConfig()
	return l.ensureList().Select(index)
}

// VisibleRange returns the inclusive range of logical item indices currently overlapping the viewport.
func (l *LevelSelect) VisibleRange() (first, last int) {
	return l.ensureList().VisibleRange()
}

// ItemBounds returns the laid-out bounds of item index.
func (l *LevelSelect) ItemBounds(index int) core.Bounds {
	return l.ensureList().ItemBounds(index)
}

// ActiveCount returns the number of currently materialized tile widgets.
func (l *LevelSelect) ActiveCount() int { return l.ensureList().ActiveCount() }

// PoolCount returns the number of idle recycled tile widgets in the pool.
func (l *LevelSelect) PoolCount() int { return l.ensureList().PoolCount() }

func (l *LevelSelect) ensureList() *ScrollList {
	if l.list == nil {
		l.list = &ScrollList{
			Selected: -1,
		}
	}
	return l.list
}

func (l *LevelSelect) effectiveItemSize() (float32, float32) {
	cols := max(1, l.Columns)
	w, h := l.ItemWidth, l.ItemHeight
	if cols > 1 || l.Direction == Horizontal {
		if w <= 0 {
			w = defaultLevelTileWidth
		}
		if h <= 0 {
			h = defaultLevelTileHeight
		}
		return w, h
	}
	if w <= 0 {
		w = defaultLevelListWidth
	}
	if h <= 0 {
		h = defaultLevelListHeight
	}
	return w, h
}

func (l *LevelSelect) effectiveSpacing() float32 {
	if l.Spacing < 0 {
		return 0
	}
	if l.Spacing == 0 {
		return defaultLevelSpacing
	}
	return l.Spacing
}

func (l *LevelSelect) syncListConfig() {
	sl := l.ensureList()
	itemW, itemH := l.effectiveItemSize()
	sl.Direction = l.Direction
	sl.Columns = max(1, l.Columns)
	sl.ItemCount = len(l.Items)
	sl.ItemWidth = itemW
	sl.ItemHeight = itemH
	sl.Spacing = l.effectiveSpacing()
	sl.Padding = l.Padding
	sl.Overscan = l.Overscan
	sl.Selected = l.Selected
	sl.Disabled = l.Disabled
	sl.FocusOrder = l.FocusOrder
	sl.Width = l.Width
	sl.Height = l.Height
	sl.MinWidth = l.MinWidth
	sl.MinHeight = l.MinHeight
	sl.Flex = l.Flex
	sl.Align = l.Align
	sl.Hidden = l.Hidden
	sl.Nav = l.Nav
	sl.Background = l.Background
	sl.Border = l.Border
	sl.CornerRadius = l.CornerRadius
	sl.DrawBackground = l.DrawBackground
	sl.FrameDrawer = l.FrameDrawer
	sl.NineSlice = l.NineSlice
	sl.OnContextMenu = l.OnContextMenu

	if l.NewItem != nil {
		sl.NewItem = l.NewItem
	} else {
		sl.NewItem = l.newDefaultTile
	}
	sl.BindItem = func(w Widget, index int) {
		if index < 0 || index >= len(l.Items) {
			return
		}
		item := l.Items[index]
		if l.BindItem != nil {
			l.BindItem(w, item, index)
			return
		}
		l.bindDefaultTile(w, item, index)
	}
	sl.OnSelect = func(index int) {
		if index < 0 || index >= len(l.Items) {
			return
		}
		item := l.Items[index]
		if item.State == LevelLocked {
			sl.Selected = l.Selected
			return
		}
		l.Selected = index
		l.hasSelected = true
		sl.Refresh()
		if l.OnSelect != nil {
			l.OnSelect(item, index)
		}
	}
}

func (l *LevelSelect) measure(theme *Theme) core.Size {
	l.syncListConfig()
	return l.list.measure(theme)
}

func (l *LevelSelect) layout(bounds core.Bounds, theme *Theme) {
	l.bounds = bounds
	l.syncListConfig()
	l.list.layout(bounds, theme)
}

func (l *LevelSelect) draw(_ *core.Drawing, _ *Theme, _ WidgetState) {}

// levelSelectTile is the default recycled card widget created by LevelSelect.
type levelSelectTile struct {
	panel  *Panel
	vbox   *VBox
	numLbl *Label
	title  *Label
	stars  *starRow
	status *Label
}

func (l *LevelSelect) newDefaultTile() Widget {
	numLbl := &Label{
		TextAlign: core.TextAlignCenter,
		Align:     AlignCenter,
		Font:      core.Font{Size: 20, Weight: core.FontWeightBold},
	}
	title := &Label{
		TextAlign: core.TextAlignCenter,
		Align:     AlignCenter,
		Font:      core.Font{Size: 12, Weight: core.FontWeightMedium},
	}
	stars := &starRow{
		MaxStars: 3,
		StarSize: 14,
		Spacing:  4,
		Align:    AlignCenter,
	}
	status := &Label{
		TextAlign: core.TextAlignCenter,
		Align:     AlignCenter,
		Font:      core.Font{Size: 11, Weight: core.FontWeightMedium},
	}
	vbox := &VBox{
		Spacing:  4,
		Align:    AlignCenter,
		Justify:  JustifyCenter,
		Children: []Widget{numLbl, title, stars, status},
	}
	panel := &Panel{
		Padding:      core.Symmetric(8, 8),
		CornerRadius: 10,
		Align:        AlignCenter,
		Child:        vbox,
	}
	return &levelSelectTileHost{
		Panel: panel,
		tile: levelSelectTile{
			panel:  panel,
			vbox:   vbox,
			numLbl: numLbl,
			title:  title,
			stars:  stars,
			status: status,
		},
	}
}

// levelSelectTileHost embeds *Panel so ScrollList lays out and draws it natively while keeping typed access to its subwidgets.
type levelSelectTileHost struct {
	*Panel
	tile levelSelectTile
}

func (l *LevelSelect) bindDefaultTile(w Widget, item LevelSelectItem, index int) {
	host, ok := w.(*levelSelectTileHost)
	if !ok {
		return
	}
	t := host.tile
	num := item.Number
	if num == "" {
		num = fmt.Sprint(index + 1)
	}
	t.numLbl.Text = num
	t.title.Text = item.Title
	if t.title.Text == "" {
		t.title.Text = item.ID
	}

	maxStars := item.MaxStars
	if maxStars <= 0 {
		maxStars = 3
	}
	t.stars.MaxStars = maxStars
	t.stars.Stars = min(max(item.Stars, 0), maxStars)
	t.stars.FilledColor = l.StarColor
	if t.stars.FilledColor == 0 {
		t.stars.FilledColor = levelColorStarFilled
	}
	t.stars.EmptyColor = l.EmptyStarColor
	if t.stars.EmptyColor == 0 {
		t.stars.EmptyColor = levelColorStarEmpty
	}

	lockedBg := l.LockedColor
	if lockedBg == 0 {
		lockedBg = levelColorLockedBg
	}
	curBorder := l.CurrentBorder
	if curBorder == 0 {
		curBorder = levelColorCurrentBorder
	}
	doneBorder := l.DoneBorder
	if doneBorder == 0 {
		doneBorder = levelColorDoneBorder
	}

	switch item.State {
	case LevelLocked:
		t.panel.Background = lockedBg
		t.panel.Border = levelColorLockedBorder
		t.numLbl.Color = levelColorLockedText
		t.title.Color = levelColorLockedText
		t.stars.Hidden = true
		t.status.Color = levelColorLockedText
		t.status.Text = firstNonEmpty(l.LockedText, "Locked")
	case LevelCurrent:
		t.panel.Background = levelColorCurrentBg
		t.panel.Border = curBorder
		t.numLbl.Color = levelColorCurrentText
		t.title.Color = levelColorCurrentText
		t.stars.Hidden = false
		t.status.Color = curBorder
		t.status.Text = firstNonEmpty(l.CurrentText, "Play")
	case LevelDone:
		t.panel.Background = levelColorDoneBg
		t.panel.Border = doneBorder
		t.numLbl.Color = levelColorDoneText
		t.title.Color = levelColorDoneText
		t.stars.Hidden = false
		t.status.Color = doneBorder
		if item.BestText != "" {
			t.status.Text = item.BestText
		} else if l.DoneText != "" {
			t.status.Text = l.DoneText
		} else {
			t.status.Text = fmt.Sprintf("%d/%d", t.stars.Stars, maxStars)
		}
	}

	if (l.hasSelected || l.Selected > 0) && l.Selected == index && item.State != LevelLocked {
		t.panel.Border = levelColorSelectedBorder
	}
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// starRow draws MaxStars vector five-point stars so star ratings render crisply regardless of font glyph coverage.
type starRow struct {
	Stars       int
	MaxStars    int
	StarSize    float32
	Spacing     float32
	FilledColor core.Color
	EmptyColor  core.Color
	Align       Align
	Hidden      bool

	bounds core.Bounds
}

func (s *starRow) Bounds() core.Bounds { return s.bounds }

func (s *starRow) spec() layoutSpec {
	return layoutSpec{
		Align:  s.Align,
		Hidden: s.Hidden,
	}
}

func (s *starRow) measure(_ *Theme) core.Size {
	n := max(1, s.MaxStars)
	sz := s.StarSize
	if sz <= 0 {
		sz = 14
	}
	sp := max(0, s.Spacing)
	w := float32(float32(n)*sz) + float32(float32(n-1)*sp)
	return applySizeConstraints(w, sz, s.spec())
}

func (s *starRow) layout(bounds core.Bounds, _ *Theme) { s.bounds = bounds }
func (s *starRow) focusable() bool                     { return false }
func (s *starRow) childWidgets() []Widget              { return nil }
func (s *starRow) setBounds(r core.Bounds)             { s.bounds = r }

func (s *starRow) draw(d *core.Drawing, _ *Theme, _ WidgetState) {
	if s.Hidden {
		return
	}
	n := max(1, s.MaxStars)
	sz := s.StarSize
	if sz <= 0 {
		sz = 14
	}
	sp := max(0, s.Spacing)
	totalW := float32(float32(n)*sz) + float32(float32(n-1)*sp)
	startX := float32(s.bounds.Origin.X) + float32((float32(s.bounds.Size.Width)-totalW)/2)
	cy := float32(s.bounds.Origin.Y) + float32(float32(s.bounds.Size.Height)/2)
	outerR := float32(sz * 0.5)
	innerR := outerR * 0.42

	filled := s.FilledColor
	if filled == 0 {
		filled = levelColorStarFilled
	}
	empty := s.EmptyStar()

	for i := range n {
		cx := startX + float32(float32(i)*(sz+sp)) + outerR
		p := starPath(cx, cy, outerR, innerR)
		if i < s.Stars {
			d.SetFillColor(filled).FillPath(p, core.NonZero)
		} else {
			d.SetStrokeColor(empty).SetLineWidth(1.5).StrokePath(p)
		}
	}
}

func (s *starRow) EmptyStar() core.Color {
	if s.EmptyColor != 0 {
		return s.EmptyColor
	}
	return levelColorStarEmpty
}

func starPath(cx, cy, outerR, innerR float32) *core.Path {
	p := new(core.Path)
	const points = 5
	for i := range points * 2 {
		r := outerR
		if i%2 == 1 {
			r = innerR
		}
		angle := -math.Pi/2 + float64(i)*math.Pi/float64(points)
		x := cx + float32(float32(math.Cos(angle))*r)
		y := cy + float32(float32(math.Sin(angle))*r)
		if i == 0 {
			p.MoveTo(x, y)
		} else {
			p.LineTo(x, y)
		}
	}
	return p.ClosePath()
}
