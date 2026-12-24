package gamewidget

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestSplitContainerLayoutDragCancelAndNav(t *testing.T) {
	t.Run("HorizontalAndVerticalLayoutAndMinClamp", func(t *testing.T) {
		first := &Button{Text: "First"}
		second := &Button{Text: "Second"}
		sc := NewSplitContainer(SplitHorizontal, first, second)
		sc.SplitRatio = 0.25
		sc.GrabberWidth = 10
		sc.MinFirst = 120
		sc.MinSecond = 80
		th := DefaultTheme()

		// Total width 410 => avail 400. 0.25*400=100, clamped up to MinFirst=120.
		sc.layout(core.Bounds{Size: core.Size{Width: 410, Height: 200}}, &th)
		if float32(sc.FirstBounds().Size.Width) != 120 {
			t.Fatalf("FirstBounds width = %v, want 120", sc.FirstBounds().Size.Width)
		}
		if float32(sc.GrabberBounds().Origin.X) != 120 || float32(sc.GrabberBounds().Size.Width) != 10 {
			t.Fatalf("GrabberBounds = %+v, want X=120 W=10", sc.GrabberBounds())
		}
		if float32(sc.SecondBounds().Origin.X) != 130 || float32(sc.SecondBounds().Size.Width) != 280 {
			t.Fatalf("SecondBounds = %+v, want X=130 W=280", sc.SecondBounds())
		}

		// When MinFirst + MinSecond > avail, splits proportionally without negative sizes.
		sc.layout(core.Bounds{Size: core.Size{Width: 110, Height: 200}}, &th) // avail = 100, mins sum to 200
		if !(float32(sc.FirstBounds().Size.Width) >= 0) || !(float32(sc.SecondBounds().Size.Width) >= 0) {
			t.Fatalf("negative pane bounds when mins exceed avail: first=%+v second=%+v", sc.FirstBounds(), sc.SecondBounds())
		}
		if !(math.Abs(float64(sc.FirstBounds().Size.Width-60)) <= 1e-2) {
			t.Fatalf("proportional first width = %v, want 60", sc.FirstBounds().Size.Width)
		}

		// Vertical orientation.
		scV := NewSplitContainer(SplitVertical, first, second)
		scV.SplitOffset = 90
		scV.GrabberWidth = 8
		scV.layout(core.Bounds{Size: core.Size{Width: 200, Height: 308}}, &th)
		if float32(scV.FirstBounds().Size.Height) != 90 || float32(scV.SecondBounds().Origin.Y) != 98 || float32(scV.SecondBounds().Size.Height) != 210 {
			t.Fatalf("vertical bounds mismatch: first=%+v grabber=%+v second=%+v", scV.FirstBounds(), scV.GrabberBounds(), scV.SecondBounds())
		}

		// Collapsed gives full space to First and hides Second.
		scV.Collapsed = true
		scV.layout(core.Bounds{Size: core.Size{Width: 200, Height: 308}}, &th)
		if float32(scV.FirstBounds().Size.Height) != 308 || scV.SecondBounds().Size.Height != 0 || scV.GrabberBounds().Size.Height != 0 {
			t.Fatalf("collapsed bounds mismatch: first=%+v grabber=%+v second=%+v", scV.FirstBounds(), scV.GrabberBounds(), scV.SecondBounds())
		}
	})

	t.Run("PointerDragCancelAndNonDraggable", func(t *testing.T) {
		first := &Panel{Width: 50, Height: 50}
		second := &Panel{Width: 50, Height: 50}
		var changes []float32
		sc := NewSplitContainer(SplitHorizontal, first, second)
		sc.SplitRatio = 0.5
		sc.GrabberWidth = 10
		sc.OnSplitChanged = func(ratio float32) {
			changes = append(changes, ratio)
		}
		root := NewRoot(sc)
		frame := core.Bounds{Size: core.Size{Width: 410, Height: 200}}
		root.Layout(frame)

		grabCenter := boundsCenter(sc.GrabberBounds())
		if !root.OnPointerDown(grabCenter) {
			t.Fatalf("OnPointerDown on grabber returned false")
		}
		if root.splitDrag != sc {
			t.Fatalf("expected root.splitDrag to capture SplitContainer")
		}
		root.OnPointerMove(core.Point{X: grabCenter.X + 80, Y: grabCenter.Y})
		if len(changes) == 0 || !(math.Abs(float64(sc.EffectiveRatio()-0.7)) <= 1e-2) || !(math.Abs(float64(sc.FirstBounds().Size.Width-280)) <= 1e-1) {
			t.Fatalf("drag did not update split: ratio=%v firstW=%v changes=%v", sc.EffectiveRatio(), sc.FirstBounds().Size.Width, changes)
		}
		root.OnPointerUp(core.Point{X: grabCenter.X + 80, Y: grabCenter.Y})
		if root.splitDrag != nil {
			t.Fatalf("splitDrag not cleared on OnPointerUp")
		}

		// Drag cancellation on hide mid-drag.
		root.Layout(frame)
		grabCenter = boundsCenter(sc.GrabberBounds())
		root.OnPointerDown(grabCenter)
		if root.splitDrag != sc {
			t.Fatalf("expected drag capture before hide")
		}
		sc.Hidden = true
		root.OnPointerMove(core.Point{X: 100, Y: 100})
		if root.splitDrag != nil {
			t.Fatalf("splitDrag not cleared when hidden mid-drag")
		}
		sc.Hidden = false
		root.Layout(frame)

		// Drag cancellation on disable mid-drag.
		grabCenter = boundsCenter(sc.GrabberBounds())
		root.OnPointerDown(grabCenter)
		sc.Disabled = true
		root.OnPointerMove(core.Point{X: 150, Y: 100})
		if root.splitDrag != nil {
			t.Fatalf("splitDrag not cleared when disabled mid-drag")
		}
		sc.Disabled = false
		root.Layout(frame)

		// Drag cancellation on OnPointerCancel.
		grabCenter = boundsCenter(sc.GrabberBounds())
		root.OnPointerDown(grabCenter)
		root.OnPointerCancel()
		if root.splitDrag != nil {
			t.Fatalf("splitDrag not cleared on OnPointerCancel")
		}

		// Draggable: Bool(false) refuses drag.
		sc.Draggable = Bool(false)
		root.Layout(frame)
		if root.OnPointerDown(boundsCenter(sc.GrabberBounds())) {
			t.Fatalf("non-draggable SplitContainer should not capture grabber drag")
		}
	})

	t.Run("KeyboardGamepadNavAndNaNGuards", func(t *testing.T) {
		first := &Button{Text: "L"}
		second := &Button{Text: "R"}
		sc := NewSplitContainer(SplitHorizontal, first, second)
		sc.SplitRatio = 0.5
		sc.GrabberWidth = 10
		root := NewRoot(sc)
		nav := NewSpatialNavigator(root)
		root.Layout(core.Bounds{Size: core.Size{Width: 410, Height: 200}})
		root.SetFocus(sc)

		before := sc.EffectiveRatio()
		if !root.OnKeyDown(core.KeyEvent{Key: "ArrowRight"}) {
			t.Fatalf("KeyRight did not adjust focused horizontal SplitContainer")
		}
		if !(sc.EffectiveRatio() > before) {
			t.Fatalf("expected ratio to increase: before=%v after=%v", before, sc.EffectiveRatio())
		}
		afterKey := sc.EffectiveRatio()
		if !nav.HandleAction(NavLeft) {
			t.Fatalf("NavLeft did not adjust focused horizontal SplitContainer")
		}
		if !(sc.EffectiveRatio() < afterKey) {
			t.Fatalf("expected NavLeft to decrease ratio: before=%v after=%v", afterKey, sc.EffectiveRatio())
		}

		// NaN/Inf guards.
		curRatio := sc.EffectiveRatio()
		if sc.SetSplitRatio(float32(math.NaN())) || sc.SetSplitRatio(float32(math.Inf(1))) {
			t.Fatalf("SetSplitRatio accepted non-finite value")
		}
		if sc.SetSplitOffset(float32(math.NaN())) || sc.SetSplitOffset(float32(math.Inf(-1))) {
			t.Fatalf("SetSplitOffset accepted non-finite value")
		}
		if sc.EffectiveRatio() != curRatio {
			t.Fatalf("non-finite calls mutated ratio")
		}
	})

	t.Run("ScreenYAMLSplitContainerRoundTrip", func(t *testing.T) {
		yamlSrc := `version: 2
designWidth: 1280
designHeight: 720
nodes:
  - id: split
    type: split_container
    direction: vertical
    width: 600
    height: 400
    splitRatio: 0.35
    minFirst: 80
    minSecond: 100
    grabberWidth: 12
    draggable: false
    clipContents: true
    children:
      - id: top
        type: label
        textKey: ui.top
      - id: bottom
        type: label
        textKey: ui.bottom
`
		doc, err := ParseScreen([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("ParseScreen split_container failed: %v", err)
		}
		encoded, err := EncodeScreen(doc)
		if err != nil {
			t.Fatalf("EncodeScreen failed: %v", err)
		}
		doc2, err := ParseScreen(encoded)
		if err != nil {
			t.Fatalf("re-ParseScreen failed: %v", err)
		}
		built, err := BuildScreen(doc2, ScreenBuildOptions{})
		if err != nil {
			t.Fatalf("BuildScreen failed: %v", err)
		}
		sc, ok := built.Widget("split").(*SplitContainer)
		if !ok {
			t.Fatalf("split widget = %T, want *SplitContainer", built.Widget("split"))
		}
		if sc.Orientation != SplitVertical || !(math.Abs(float64(sc.SplitRatio-0.35)) <= 1e-4) ||
			sc.MinFirst != 80 || sc.MinSecond != 100 || sc.GrabberWidth != 12 || sc.IsDraggable() || !sc.ClipContents {
			t.Fatalf("unexpected SplitContainer fields: %+v", sc)
		}
		if sc.First == nil || sc.Second == nil {
			t.Fatalf("expected both First and Second panes populated")
		}
	})
}

func TestTreeHierarchyInteractionScrollAndCycleSafety(t *testing.T) {
	t.Run("ExpandCollapseSelectActivateAndNav", func(t *testing.T) {
		child1 := &TreeItem{ID: "c1", Text: "Child 1", Columns: []string{"10 KB"}}
		childDisabled := &TreeItem{ID: "c2", Text: "Child 2 (disabled)", Disabled: true}
		childNonSel := &TreeItem{ID: "c3", Text: "Section", Selectable: Bool(false)}
		child3 := &TreeItem{ID: "c4", Text: "Child 4", Columns: []string{"42 KB"}}
		folder := &TreeItem{
			ID:       "folder",
			Text:     "Folder",
			Expanded: false,
			Children: []*TreeItem{child1, childDisabled, childNonSel, child3},
		}
		leaf := &TreeItem{ID: "leaf", Text: "Leaf", Icon: core.ImageSource{URI: "asset:leaf.png", Size: core.Size{Width: 16, Height: 16}}}

		var selectedIDs []string
		var activatedIDs []string
		var toggled []string
		tree := NewTree(folder, leaf)
		tree.ColumnTitles = []string{"Name", "Size"}
		tree.OnSelect = func(it *TreeItem) { selectedIDs = append(selectedIDs, it.ID) }
		tree.OnActivate = func(it *TreeItem) { activatedIDs = append(activatedIDs, it.ID) }
		tree.OnToggle = func(it *TreeItem, expanded bool) {
			state := "closed"
			if expanded {
				state = "open"
			}
			toggled = append(toggled, it.ID+":"+state)
		}

		root := NewRoot(tree)
		nav := NewSpatialNavigator(root)
		frame := core.Bounds{Size: core.Size{Width: 320, Height: 220}}
		root.Layout(frame)

		if len(tree.VisibleItems()) != 2 {
			t.Fatalf("initial VisibleItems = %d, want 2", len(tree.VisibleItems()))
		}

		// Clicking disclosure on folder expands it without needing to select it first.
		discPt := boundsCenter(tree.DisclosureBounds(0))
		if !root.OnPointerDown(discPt) || !root.OnPointerUp(discPt) {
			t.Fatalf("disclosure click not handled")
		}
		if !folder.Expanded || len(tree.VisibleItems()) != 6 {
			t.Fatalf("expected folder expanded with 6 visible rows, got expanded=%v rows=%d", folder.Expanded, len(tree.VisibleItems()))
		}
		if len(toggled) != 1 || toggled[0] != "folder:open" {
			t.Fatalf("toggled = %v, want [folder:open]", toggled)
		}

		// Click row 1 (c1) selects it.
		row1Pt := boundsCenter(tree.RowBounds(1))
		root.OnPointerDown(row1Pt)
		root.OnPointerUp(row1Pt)
		if tree.SelectedID != "c1" {
			t.Fatalf("SelectedID = %q, want c1", tree.SelectedID)
		}

		// Keyboard Down skips disabled c2 and non-selectable c3 to land on c4.
		root.SetFocus(tree)
		if !root.OnKeyDown(core.KeyEvent{Key: "ArrowDown"}) {
			t.Fatalf("KeyDown not handled by Tree")
		}
		if tree.SelectedID != "c4" {
			t.Fatalf("SelectedID after KeyDown = %q, want c4 (skipping disabled & non-selectable)", tree.SelectedID)
		}

		// KeyLeft on leaf child jumps to parent "folder".
		if !root.OnKeyDown(core.KeyEvent{Key: "ArrowLeft"}) {
			t.Fatalf("KeyLeft not handled")
		}
		if tree.SelectedID != "folder" {
			t.Fatalf("SelectedID after KeyLeft from child = %q, want folder", tree.SelectedID)
		}

		// KeyLeft on expanded folder collapses it.
		if !root.OnKeyDown(core.KeyEvent{Key: "ArrowLeft"}) {
			t.Fatalf("KeyLeft collapse not handled")
		}
		if folder.Expanded {
			t.Fatalf("expected folder collapsed after KeyLeft")
		}

		// Gamepad NavRight expands folder; second NavRight moves into first selectable child c1.
		if !nav.HandleAction(NavRight) || !folder.Expanded {
			t.Fatalf("NavRight did not expand folder")
		}
		if !nav.HandleAction(NavRight) || tree.SelectedID != "c1" {
			t.Fatalf("second NavRight did not move into c1, SelectedID=%q", tree.SelectedID)
		}

		// Confirm fires OnActivate.
		if !nav.Confirm() {
			t.Fatalf("Confirm on Tree returned false")
		}
		if len(activatedIDs) != 1 || activatedIDs[0] != "c1" {
			t.Fatalf("activatedIDs = %v, want [c1]", activatedIDs)
		}

		// Draw with Theme.Styles and TextScale to exercise styled rendering + clipping.
		th := DefaultTheme()
		th.TextScale = 1.5
		root.Theme = &th
		root.Layout(frame)
		d := &core.Drawing{}
		root.Draw(d, frame)
		if !hasClipOp(d.Ops) {
			t.Fatalf("expected Tree to emit DrawClip op")
		}
	})

	t.Run("ScrollingWithWheelAndClipping", func(t *testing.T) {
		items := make([]*TreeItem, 20)
		for i := range items {
			items[i] = &TreeItem{ID: string(rune('a' + i)), Text: "Row"}
		}
		tree := NewTree(items...)
		tree.RowHeight = 24
		root := NewRoot(tree)
		frame := core.Bounds{Size: core.Size{Width: 200, Height: 96}}
		root.Layout(frame)

		if !(tree.MaxScroll() > 0) {
			t.Fatalf("expected positive MaxScroll, got %v", tree.MaxScroll())
		}
		if !root.OnWheel(core.WheelEvent{Position: core.Point{X: 50, Y: 50}, Delta: core.Point{Y: -2}}) {
			t.Fatalf("wheel on Tree not handled")
		}
		if !(tree.ScrollOffset() > 0) {
			t.Fatalf("expected ScrollOffset > 0 after negative wheel Y, got %v", tree.ScrollOffset())
		}
	})

	t.Run("CyclicTreeIsDeterministicAndSafe", func(t *testing.T) {
		a := &TreeItem{ID: "a", Text: "A", Expanded: true}
		b := &TreeItem{ID: "b", Text: "B", Expanded: true}
		a.Children = []*TreeItem{a, b} // self-cycle + child
		b.Children = []*TreeItem{a}    // ancestor cycle

		tree := &Tree{Root: a}
		vis := tree.VisibleItems()
		if len(vis) != 2 || vis[0] != a || vis[1] != b {
			t.Fatalf("cyclic VisibleItems = %d, want [a, b]", len(vis))
		}
		if tree.FindByID("missing") != nil {
			t.Fatalf("FindByID(missing) should return nil without looping")
		}
		if tree.FindByID("b") != b {
			t.Fatalf("FindByID(b) did not return b")
		}
		tree.CollapseAll()
		tree.ExpandAll()
		th := DefaultTheme()
		tree.layout(core.Bounds{Size: core.Size{Width: 200, Height: 120}}, &th)
		d := &core.Drawing{}
		tree.draw(d, &th, WidgetState{Focused: true})
	})
}

func TestSpinBoxStepperInputWheelNavAndBounds(t *testing.T) {
	t.Run("ButtonsWheelTypingClampingAndWrap", func(t *testing.T) {
		var changed []float64
		sb := NewSpinBox(0, 10, 2.5)
		sb.Value = 5
		sb.Precision = 1
		sb.Prefix = "$"
		sb.Suffix = " USD"
		sb.OnChange = func(v float64) { changed = append(changed, v) }

		root := NewRoot(sb)
		frame := core.Bounds{Size: core.Size{Width: 220, Height: 40}}
		root.Layout(frame)

		if got := sb.DisplayText(); got != "$5.0 USD" {
			t.Fatalf("DisplayText = %q, want %q", got, "$5.0 USD")
		}

		// Click '+' button -> 7.5
		if !root.OnPointerDown(boundsCenter(sb.IncrementBounds())) || !root.OnPointerUp(boundsCenter(sb.IncrementBounds())) {
			t.Fatalf("increment button click failed")
		}
		if sb.Value != 7.5 {
			t.Fatalf("Value after + click = %v, want 7.5", sb.Value)
		}

		// Click '-' button -> 5.0
		root.OnPointerDown(boundsCenter(sb.DecrementBounds()))
		root.OnPointerUp(boundsCenter(sb.DecrementBounds()))
		if sb.Value != 5.0 {
			t.Fatalf("Value after - click = %v, want 5.0", sb.Value)
		}

		// Wheel up increments, wheel down decrements.
		if !root.OnWheel(core.WheelEvent{Position: boundsCenter(sb.FieldBounds()), Delta: core.Point{Y: 1}}) {
			t.Fatalf("wheel up not handled")
		}
		if sb.Value != 7.5 {
			t.Fatalf("Value after wheel up = %v, want 7.5", sb.Value)
		}
		root.OnWheel(core.WheelEvent{Position: boundsCenter(sb.FieldBounds()), Delta: core.Point{Y: -1}})
		if sb.Value != 5.0 {
			t.Fatalf("Value after wheel down = %v, want 5.0", sb.Value)
		}

		// Keyboard Up/Down/PageUp/Home/End.
		root.SetFocus(sb)
		root.OnKeyDown(core.KeyEvent{Key: "ArrowUp"})
		if sb.Value != 7.5 {
			t.Fatalf("KeyUp value = %v, want 7.5", sb.Value)
		}
		root.OnKeyDown(core.KeyEvent{Key: "End"})
		if sb.Value != 10 {
			t.Fatalf("KeyEnd value = %v, want 10", sb.Value)
		}
		root.OnKeyDown(core.KeyEvent{Key: "Home"})
		if sb.Value != 0 {
			t.Fatalf("KeyHome value = %v, want 0", sb.Value)
		}

		// Wrap enabled: stepping down from Min wraps to Max; stepping up from Max wraps to Min.
		sb.Wrap = true
		sb.StepBy(-1)
		if sb.Value != 10 {
			t.Fatalf("Wrap decrement from 0 = %v, want 10", sb.Value)
		}
		sb.StepBy(1)
		if sb.Value != 0 {
			t.Fatalf("Wrap increment from 10 = %v, want 0", sb.Value)
		}
		sb.Wrap = false

		// Direct keyboard typing + Enter commit.
		root.OnKeyDown(core.KeyEvent{Key: "8"})
		root.OnKeyDown(core.KeyEvent{Key: "."})
		root.OnKeyDown(core.KeyEvent{Key: "5"})
		root.OnKeyDown(core.KeyEvent{Key: "Enter"})
		if sb.Value != 8.5 {
			t.Fatalf("typed commit Value = %v, want 8.5", sb.Value)
		}

		// Typing invalid text + Escape reverts cleanly.
		root.OnKeyDown(core.KeyEvent{Key: "-"})
		root.OnKeyDown(core.KeyEvent{Key: "Escape"})
		if sb.Value != 8.5 {
			t.Fatalf("Escape should keep 8.5, got %v", sb.Value)
		}

		// Editable: Bool(false) blocks direct typing.
		sb.Editable = Bool(false)
		if root.OnKeyDown(core.KeyEvent{Key: "2"}) {
			t.Fatalf("non-editable SpinBox should ignore typed digits")
		}

		// NaN / Inf / inverted Min > Max guards.
		sbInv := &SpinBox{Min: 20, Max: 10, Step: 1, Value: 15}
		sbInv.SetValue(math.NaN())
		sbInv.SetValue(math.Inf(1))
		sbInv.SetValue(math.Inf(-1))
		if sbInv.Value != 15 {
			t.Fatalf("NaN/Inf mutated Value: %v", sbInv.Value)
		}
		sbInv.SetValue(5)
		if sbInv.Value != 10 {
			t.Fatalf("inverted Min=20 Max=10 should clamp 5 to 10, got %v", sbInv.Value)
		}
		sbInv.SetValue(50)
		if sbInv.Value != 20 {
			t.Fatalf("inverted Min=20 Max=10 should clamp 50 to 20, got %v", sbInv.Value)
		}
	})

	t.Run("GamepadNavLeftRightAdjustsUpDownMovesFocus", func(t *testing.T) {
		topBtn := &Button{Text: "Top", Height: 36}
		sb := NewSpinBox(0, 100, 5)
		sb.Value = 20
		sb.Height = 36
		vbox := &VBox{Spacing: 8, Children: []Widget{topBtn, sb}}
		root := NewRoot(vbox)
		nav := NewSpatialNavigator(root)
		root.Layout(core.Bounds{Size: core.Size{Width: 240, Height: 120}})
		root.SetFocus(sb)

		if !nav.HandleAction(NavRight) || sb.Value != 25 {
			t.Fatalf("NavRight on SpinBox = %v, want 25", sb.Value)
		}
		if !nav.HandleAction(NavLeft) || sb.Value != 20 {
			t.Fatalf("NavLeft on SpinBox = %v, want 20", sb.Value)
		}
		if !nav.HandleAction(NavUp) || root.Focused() != topBtn {
			t.Fatalf("NavUp from SpinBox should move focus to topBtn, got %T", root.Focused())
		}
	})

	t.Run("ScreenYAMLSpinBoxRoundTrip", func(t *testing.T) {
		yamlSrc := `version: 2
designWidth: 1280
designHeight: 720
nodes:
  - id: qty
    type: spin_box
    min: 1
    max: 99
    value: 12
    step: 1
    precision: 0
    prefix: "x"
    suffix: " pcs"
    editable: false
    width: 180
    height: 40
`
		doc, err := ParseScreen([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("ParseScreen spin_box failed: %v", err)
		}
		encoded, err := EncodeScreen(doc)
		if err != nil {
			t.Fatalf("EncodeScreen failed: %v", err)
		}
		doc2, err := ParseScreen(encoded)
		if err != nil {
			t.Fatalf("re-ParseScreen failed: %v", err)
		}
		built, err := BuildScreen(doc2, ScreenBuildOptions{})
		if err != nil {
			t.Fatalf("BuildScreen failed: %v", err)
		}
		sb, ok := built.Widget("qty").(*SpinBox)
		if !ok {
			t.Fatalf("qty widget = %T, want *SpinBox", built.Widget("qty"))
		}
		if sb.Min != 1 || sb.Max != 99 || sb.Value != 12 || sb.Step != 1 || sb.Prefix != "x" || sb.Suffix != " pcs" || sb.IsEditable() {
			t.Fatalf("unexpected SpinBox fields: %+v", sb)
		}
	})
}

func TestColorPickerAndColorButtonInteractionNavAndCapture(t *testing.T) {
	t.Run("HSVRoundTripAndHuePreservation", func(t *testing.T) {
		samples := []core.Color{
			core.Color(0xff0000ff),
			core.Color(0x00ff00ff),
			core.Color(0x0000ffff),
			core.Color(0xf0a03080),
			core.Color(0xffffffff),
			core.Color(0x000000ff),
		}
		for _, want := range samples {
			cp := NewColorPicker(want)
			cp.ShowAlpha = true
			h, s, v, a := cp.HSV()
			cp2 := NewColorPicker(0)
			cp2.ShowAlpha = true
			cp2.SetHSV(h, s, v, a)
			got := cp2.Color
			if got != want {
				t.Fatalf("HSV round-trip mismatch: want %#08x got %#08x (hsva=%v,%v,%v,%v)", want, got, h, s, v, a)
			}
		}

		// Hue stays preserved when value drops to 0 (black) and rises again.
		cp := NewColorPicker(core.Color(0x00ff00ff)) // hue = 120
		cp.SetHSV(120, 1, 0, 1)
		h, _, v, _ := cp.HSV()
		if !(math.Abs(float64(h-120)) <= 1e-2) || v != 0 {
			t.Fatalf("expected hue preserved at 120 when V=0, got h=%v v=%v", h, v)
		}

		// NaN/Inf guards in SetHSV.
		before := cp.Color
		if cp.SetHSV(float32(math.NaN()), 0.5, 0.5, 1) || cp.SetHSV(100, float32(math.Inf(1)), 0.5, 1) {
			t.Fatalf("SetHSV accepted non-finite input")
		}
		if cp.Color != before {
			t.Fatalf("non-finite SetHSV mutated Color")
		}
	})

	t.Run("PointerDragSVHueAlphaPresetsHexAndCaptureCleanup", func(t *testing.T) {
		var changes []core.Color
		cp := NewColorPicker(core.Color(0xff0000ff))
		cp.ShowAlpha = true
		cp.Presets = []core.Color{core.RGB(0x112233), core.RGB(0x44aa88)}
		cp.OnChange = func(c core.Color) { changes = append(changes, c) }

		root := NewRoot(cp)
		frame := core.Bounds{Size: core.Size{Width: 260, Height: 300}}
		root.Layout(frame)

		// Drag SV square to bottom-right (S=1, V=0 => black).
		sv := cp.SVBounds()
		if !root.OnPointerDown(boundsCenter(sv)) {
			t.Fatalf("pointer down on SV square not handled")
		}
		if root.colorDrag != cp {
			t.Fatalf("expected colorDrag capture on SV drag")
		}
		root.OnPointerMove(core.Point{X: sv.Origin.X + sv.Size.Width, Y: sv.Origin.Y + sv.Size.Height})
		if _, _, v, _ := cp.HSV(); !(v <= 0.01) {
			t.Fatalf("expected V near 0 at SV bottom-right, got %v", v)
		}
		root.OnPointerUp(core.Point{X: sv.Origin.X + sv.Size.Width, Y: sv.Origin.Y + sv.Size.Height})
		if root.colorDrag != nil {
			t.Fatalf("colorDrag not cleared on OnPointerUp")
		}

		// Drag Hue bar to middle (hue ~ 180).
		hue := cp.HueBounds()
		root.OnPointerDown(boundsCenter(hue))
		if root.colorDrag != cp {
			t.Fatalf("expected colorDrag capture on Hue bar")
		}
		h, _, _, _ := cp.HSV()
		if !(math.Abs(float64(h-180)) <= 5) {
			t.Fatalf("expected Hue near 180 at midpoint, got %v", h)
		}
		// Cancel capture when hidden mid-drag.
		cp.Hidden = true
		root.OnPointerMove(core.Point{X: hue.Origin.X, Y: hue.Origin.Y})
		if root.colorDrag != nil {
			t.Fatalf("colorDrag not cleared when ColorPicker hidden mid-drag")
		}
		cp.Hidden = false
		root.Layout(frame)

		// Drag Alpha bar to left edge (alpha ~ 0) and cancel via OnPointerCancel.
		alpha := cp.AlphaBounds()
		root.OnPointerDown(core.Point{X: alpha.Origin.X, Y: alpha.Origin.Y + alpha.Size.Height/2})
		if _, _, _, a := cp.HSV(); !(a <= 0.05) {
			t.Fatalf("expected alpha near 0 at left edge, got %v", a)
		}
		root.OnPointerCancel()
		if root.colorDrag != nil {
			t.Fatalf("colorDrag not cleared on OnPointerCancel")
		}

		// Preset click sets exact preset color.
		p1 := cp.PresetBounds(1)
		root.OnPointerDown(boundsCenter(p1))
		root.OnPointerUp(boundsCenter(p1))
		if cp.Color != core.RGB(0x44aa88) {
			t.Fatalf("Preset click color = %#08x, want %#08x", cp.Color, core.RGB(0x44aa88))
		}

		// Hex edit via SetHex and via keyboard.
		if !cp.SetHex("#12345680") {
			t.Fatalf("SetHex(#12345680) failed")
		}
		if cp.Color != core.Color(0x12345680) || cp.Hex() != "#12345680" {
			t.Fatalf("SetHex result = %#08x (%q)", cp.Color, cp.Hex())
		}
		if cp.SetHex("not-a-hex") {
			t.Fatalf("SetHex accepted invalid string")
		}

		// Keyboard & gamepad fine adjustment + part cycling.
		root.SetFocus(cp)
		cp.SetActivePart(ColorPartHue)
		hBefore, _, _, _ := cp.HSV()
		root.OnKeyDown(core.KeyEvent{Key: "ArrowRight", Modifiers: core.Modifiers{Shift: true}})
		hFine, _, _, _ := cp.HSV()
		if !(math.Abs(float64(hFine-hBefore-1)) <= 0.1) {
			t.Fatalf("Shift+Right fine hue step = %v -> %v, want +1 deg", hBefore, hFine)
		}
		nav := NewSpatialNavigator(root)
		if !nav.HandleAction(NavNextTab) || cp.ActivePart() != ColorPartAlpha {
			t.Fatalf("NavNextTab should advance Hue -> Alpha, got %v", cp.ActivePart())
		}

		// Draw with TextScale > 1.
		th := DefaultTheme()
		th.TextScale = 1.4
		root.Theme = &th
		root.Layout(frame)
		d := &core.Drawing{}
		root.Draw(d, frame)
		if len(d.Ops) == 0 {
			t.Fatalf("ColorPicker produced no draw ops")
		}
	})

	t.Run("ColorButtonPopupViewportAndScreenYAMLRoundTrip", func(t *testing.T) {
		var picked core.Color
		cb := NewColorButton(core.RGB(0x2266cc))
		cb.ShowAlpha = true
		cb.Presets = []core.Color{core.RGB(0xff0000), core.RGB(0x00ff00)}
		cb.OnChange = func(c core.Color) { picked = c }

		vp := NewViewport(800, 600, ScaleExpand)
		canvas := &ScreenCanvas{
			Items: []AnchoredItem{
				{
					Widget:      cb,
					Anchor:      AnchorTopLeft,
					Offset:      ScreenOffsetDoc{X: 40, Y: 40},
					FixedWidth:  120,
					FixedHeight: 36,
				},
			},
		}
		root := NewRoot(canvas)
		root.Viewport = &vp
		host := core.Bounds{Size: core.Size{Width: 1000, Height: 600}}
		root.Layout(host)

		// Click ColorButton swatch -> opens popup picker.
		btnWinPt := vp.VirtualToWindow(boundsCenter(cb.Bounds()))
		if !root.OnPointerDown(btnWinPt) || !root.OnPointerUp(btnWinPt) {
			t.Fatalf("click on ColorButton failed")
		}
		if !cb.IsOpen() || !root.colorPopupOpen() {
			t.Fatalf("expected ColorButton popup open after click")
		}

		// Draw exercises floating popup rendering.
		d := &core.Drawing{}
		root.Draw(d, host)

		// Click second preset inside the open popup -> updates ColorButton and fires OnChange.
		p1 := cb.Picker().PresetBounds(1)
		if !root.OnPointerDown(boundsCenter(p1)) || !root.OnPointerUp(boundsCenter(p1)) {
			t.Fatalf("click on preset inside ColorButton popup failed")
		}
		if cb.Color != core.RGB(0x00ff00) || picked != core.RGB(0x00ff00) {
			t.Fatalf("ColorButton color=%#08x picked=%#08x, want %#08x", cb.Color, picked, core.RGB(0x00ff00))
		}

		// Escape closes popup and restores focus to ColorButton.
		if !root.OnKeyDown(core.KeyEvent{Key: "Escape"}) {
			t.Fatalf("Escape did not close ColorButton popup")
		}
		if cb.IsOpen() || root.colorPopupOpen() {
			t.Fatalf("expected ColorButton popup closed after Escape")
		}
		if root.Focused() != cb {
			t.Fatalf("expected focus restored to ColorButton, got %T", root.Focused())
		}

		// Screen YAML round-trip for color_button.
		yamlSrc := `version: 2
designWidth: 1280
designHeight: 720
nodes:
  - id: accent_color
    type: color_button
    textKey: ui.accent
    background: "#33aa66cc"
    showAlpha: true
    showHex: true
    width: 140
    height: 40
`
		doc, err := ParseScreen([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("ParseScreen color_button failed: %v", err)
		}
		encoded, err := EncodeScreen(doc)
		if err != nil {
			t.Fatalf("EncodeScreen failed: %v", err)
		}
		doc2, err := ParseScreen(encoded)
		if err != nil {
			t.Fatalf("re-ParseScreen failed: %v", err)
		}
		built, err := BuildScreen(doc2, ScreenBuildOptions{})
		if err != nil {
			t.Fatalf("BuildScreen failed: %v", err)
		}
		builtCB, ok := built.Widget("accent_color").(*ColorButton)
		if !ok {
			t.Fatalf("accent_color widget = %T, want *ColorButton", built.Widget("accent_color"))
		}
		if builtCB.Color != core.Color(0x33aa66cc) || !builtCB.ShowAlpha || !builtCB.ShowHex {
			t.Fatalf("unexpected built ColorButton: color=%#08x showAlpha=%v showHex=%v", builtCB.Color, builtCB.ShowAlpha, builtCB.ShowHex)
		}
	})
}
