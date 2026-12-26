package gamewidget

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestClipContentsZeroSizeClipsDrawingHitWheelAndFocusRing(t *testing.T) {
	containers := []struct {
		name  string
		build func(child Widget) Widget
	}{
		{"Panel", func(child Widget) Widget { return &Panel{ClipContents: true, Child: child} }},
		{"VBox", func(child Widget) Widget { return &VBox{ClipContents: true, Children: []Widget{child}} }},
		{"HBox", func(child Widget) Widget { return &HBox{ClipContents: true, Children: []Widget{child}} }},
		{"Flow", func(child Widget) Widget { return &Flow{ClipContents: true, Children: []Widget{child}} }},
		{"Grid", func(child Widget) Widget { return &Grid{Columns: 1, ClipContents: true, Children: []Widget{child}} }},
		{"ScreenCanvas", func(child Widget) Widget {
			return &ScreenCanvas{ClipContents: true, Items: []AnchoredItem{{Widget: child, Anchor: AnchorTopLeft}}}
		}},
		{"SplitContainer", func(child Widget) Widget {
			return &SplitContainer{ClipContents: true, First: child, Second: &ColorRect{}}
		}},
	}

	for _, tc := range containers {
		t.Run(tc.name, func(t *testing.T) {
			var clicked int
			btn := &Button{Text: "Leak", Width: 120, Height: 40, OnClick: func() { clicked++ }}
			scroll := &Scroll{Vertical: true, Width: 120, Height: 40, Child: &VBox{Children: []Widget{btn, &ColorRect{Width: 120, Height: 200}}}}
			c := tc.build(scroll)
			root := NewRoot(&ScreenCanvas{
				Items: []AnchoredItem{
					{Widget: c, Anchor: AnchorTopLeft, FixedWidth: 0, FixedHeight: 0},
				},
			})
			nav := NewSpatialNavigator(root)
			frame := core.Bounds{Size: core.Size{Width: 300, Height: 200}}
			root.Layout(frame)
			// Force zero container bounds and overflowing child bounds to simulate collapsed container.
			c.setBounds(core.Bounds{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 0, Height: 0}})
			scroll.setBounds(core.Bounds{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 120, Height: 40}})
			btn.setBounds(core.Bounds{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 120, Height: 40}})

			// Hit-test, pointer down, and wheel must all be blocked by zero-size clipped container.
			pt := core.Point{X: 50, Y: 25}
			if hit := root.HitTest(pt); hit != nil {
				t.Fatalf("%s zero-size ClipContents leaked HitTest: %T", tc.name, hit)
			}
			if root.OnPointerDown(pt) {
				t.Fatalf("%s zero-size ClipContents leaked OnPointerDown", tc.name)
			}
			if root.OnWheel(core.WheelEvent{Position: pt, Delta: core.Point{Y: -20}}) {
				t.Fatalf("%s zero-size ClipContents leaked OnWheel", tc.name)
			}
			if clicked != 0 {
				t.Fatalf("clicked = %d, want 0", clicked)
			}

			// Drawing must skip child ops completely when container is zero-sized with ClipContents=true.
			d := &core.Drawing{}
			th := DefaultTheme()
			root.drawWidget(d, c, &th, 1)
			for _, op := range d.Ops {
				if d.OpText(&op) == "Leak" {
					t.Fatalf("%s zero-size ClipContents leaked child text draw op", tc.name)
				}
			}

			// Focus ring for a focused child inside a zero-size clipped container must be skipped.
			root.SetFocus(btn)
			df := &core.Drawing{}
			nav.DrawFocusRing(df)
			for _, op := range df.Ops {
				if op.Kind == core.DrawStroke {
					t.Fatalf("%s zero-size ClipContents leaked focus ring stroke", tc.name)
				}
			}
		})
	}
}

func TestTreeStructLiteralHideRootEmptyIDAndPageStep(t *testing.T) {
	t.Run("StructLiteralHasNoInitialHoverOrPress", func(t *testing.T) {
		tree := &Tree{
			Items: []*TreeItem{
				{ID: "a", Text: "Alpha"},
				{ID: "b", Text: "Beta"},
			},
		}
		if tree.hoveredRowOne != 0 || tree.pressedRowOne != 0 {
			t.Fatalf("struct literal Tree had hoveredRowOne=%d pressedRowOne=%d, want 0, 0", tree.hoveredRowOne, tree.pressedRowOne)
		}
		// Nil-theme draw must not panic.
		tree.layout(core.Bounds{Size: core.Size{Width: 200, Height: 100}}, nil)
		d := &core.Drawing{}
		tree.draw(d, nil, WidgetState{})
		if len(d.Ops) == 0 {
			t.Fatalf("expected draw ops with nil theme")
		}
	})

	t.Run("HideRootExcludesRootFromFindByIDAndSelect", func(t *testing.T) {
		c1 := &TreeItem{ID: "child1", Text: "Child 1"}
		hiddenRoot := &TreeItem{ID: "root_secret", Text: "Root", Expanded: true, Children: []*TreeItem{c1}}
		tree := &Tree{Root: hiddenRoot, HideRoot: true}

		if got := tree.FindByID("root_secret"); got != nil {
			t.Fatalf("FindByID returned hidden root %+v, want nil", got)
		}
		if tree.Select("root_secret") {
			t.Fatalf("Select(hiddenRoot) returned true, want false")
		}
		if got := tree.FindByID("child1"); got != c1 {
			t.Fatalf("FindByID(child1) = %v, want c1", got)
		}
		if !tree.Select("child1") || tree.SelectedItem() != c1 {
			t.Fatalf("Select(child1) failed")
		}
	})

	t.Run("EmptyIDItemsNavigateAndSelectByPointerIdentity", func(t *testing.T) {
		a := &TreeItem{Text: "First"}
		b := &TreeItem{Text: "Second"}
		c := &TreeItem{Text: "Third"}
		var selected []*TreeItem
		tree := &Tree{
			Items:    []*TreeItem{a, b, c},
			OnSelect: func(it *TreeItem) { selected = append(selected, it) },
		}
		root := NewRoot(tree)
		root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 120}})
		root.SetFocus(tree)

		root.OnKeyDown(core.KeyEvent{Key: "ArrowDown"})
		if tree.SelectedItem() != a {
			t.Fatalf("first ArrowDown selected %v, want a", tree.SelectedItem())
		}
		root.OnKeyDown(core.KeyEvent{Key: "ArrowDown"})
		if tree.SelectedItem() != b {
			t.Fatalf("second ArrowDown selected %v, want b", tree.SelectedItem())
		}
		root.OnKeyDown(core.KeyEvent{Key: "ArrowDown"})
		if tree.SelectedItem() != c {
			t.Fatalf("third ArrowDown selected %v, want c", tree.SelectedItem())
		}
		if len(selected) != 3 || selected[0] != a || selected[1] != b || selected[2] != c {
			t.Fatalf("OnSelect calls = %d, want [a, b, c]", len(selected))
		}
	})

	t.Run("PageStepReversesAtDisabledEdgeAndNilChildExpandGuard", func(t *testing.T) {
		selfOnly := &TreeItem{ID: "self", Text: "Self"}
		selfOnly.Children = []*TreeItem{nil, selfOnly}
		a := &TreeItem{ID: "a", Text: "A"}
		b := &TreeItem{ID: "b", Text: "B"}
		dis := &TreeItem{ID: "d", Text: "Disabled", Disabled: true}
		tree := &Tree{
			Items:        []*TreeItem{a, b, selfOnly, dis},
			ColumnTitles: []string{"Name"},
		}
		if tree.SetExpanded("self", true) {
			t.Fatalf("SetExpanded should reject item with only nil/self-cycle children")
		}
		root := NewRoot(tree)
		// Tight height clips column header cleanly.
		root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 16}})
		d := &core.Drawing{}
		root.Draw(d, core.Bounds{Size: core.Size{Width: 200, Height: 16}})
		if !hasClipOp(d.Ops) {
			t.Fatalf("expected DrawClip around column header")
		}

		// PageDown from a onto disabled last row should reverse to land on selfOnly (nearest enabled row).
		root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 80}})
		tree.Select("a")
		if !tree.pageStep(1) {
			t.Fatalf("pageStep(1) returned false")
		}
		if tree.SelectedID != "self" {
			t.Fatalf("pageStep(1) landed on %q, want self (nearest enabled before disabled edge)", tree.SelectedID)
		}
	})
}

func TestColorButtonTransparentBlackAndPopupLifecycle(t *testing.T) {
	t.Run("ShowAlphaPreservesTransparentBlack", func(t *testing.T) {
		var last core.Color = 0xffffffff
		var calls int
		cb := &ColorButton{
			ShowAlpha: true,
			ShowHex:   true,
			OnChange: func(c core.Color) {
				last = c
				calls++
			},
		}
		if !cb.SetColor(core.Color(0)) {
			t.Fatalf("SetColor(0) on ShowAlpha ColorButton returned false")
		}
		if cb.Color != 0 || cb.effectiveColor() != 0 || last != 0 || calls != 1 {
			t.Fatalf("expected transparent black preserved: Color=%#08x eff=%#08x last=%#08x calls=%d", cb.Color, cb.effectiveColor(), last, calls)
		}
		if cb.displayLabel() != "#00000000" {
			t.Fatalf("displayLabel = %q, want #00000000", cb.displayLabel())
		}
		p := cb.Picker()
		if p.Color != 0 || p.Hex() != "#00000000" {
			t.Fatalf("synced Picker lost transparent black: Color=%#08x Hex=%q", p.Color, p.Hex())
		}
		// Nil-theme draw must not panic and must preserve color.
		cb.layout(core.Bounds{Size: core.Size{Width: 120, Height: 36}}, nil)
		d := &core.Drawing{}
		cb.draw(d, nil, WidgetState{})
		if cb.Color != 0 {
			t.Fatalf("Draw clobbered transparent black to %#08x", cb.Color)
		}
	})

	t.Run("OpenBeforeLayoutHideDisableUnmountAndContextMenu", func(t *testing.T) {
		cb := NewColorButton(core.RGB(0x4488cc))
		cb.Width, cb.Height = 100, 36
		var ctxCalled int
		other := &Button{Text: "Other", Width: 100, Height: 36, OnContextMenu: func(core.Point) { ctxCalled++ }}
		box := &HBox{Spacing: 220, Children: []Widget{cb, other}}
		root := NewRoot(box)

		// Opening before first Layout syncs onto Root on first Layout.
		if !cb.Open() {
			t.Fatalf("Open() before Layout returned false")
		}
		frame := core.Bounds{Size: core.Size{Width: 500, Height: 400}}
		root.Layout(frame)
		if !root.colorPopupOpen() {
			t.Fatalf("expected colorPopupOpen() == true after Layout")
		}

		// Right-clicking outside popup closes popup and dispatches context menu.
		otherCenter := boundsCenter(other.Bounds())
		root.OnContextMenu(otherCenter)
		if root.colorPopupOpen() || cb.IsOpen() {
			t.Fatalf("expected OnContextMenu outside popup to close colorPopup")
		}
		if ctxCalled != 1 {
			t.Fatalf("ctxCalled = %d, want 1", ctxCalled)
		}

		// Reopen, then open a local popup menu -> closes colorPopup cleanly.
		cb.Open()
		root.Layout(frame)
		root.openLocalPopup(Menu{Items: []MenuItem{{ID: "x", Text: "X"}}}, MenuAt(other.Bounds()), other, nil)
		if root.colorPopupOpen() || cb.IsOpen() {
			t.Fatalf("openLocalPopup should close colorPopup")
		}
		root.closeLocalPopup()

		// Reopen, then disable cb -> colorPopupOpen() auto-closes it.
		cb.Open()
		cb.Disabled = true
		if root.colorPopupOpen() || cb.IsOpen() {
			t.Fatalf("disabling open ColorButton should auto-close colorPopup")
		}
		cb.Disabled = false

		// Reopen, then hide cb -> auto-closes.
		cb.Open()
		cb.Hidden = true
		if root.colorPopupOpen() || cb.IsOpen() {
			t.Fatalf("hiding open ColorButton should auto-close colorPopup")
		}
		cb.Hidden = false

		// Reopen, then unmount cb from tree -> auto-closes.
		cb.Open()
		box.Children = []Widget{other}
		if root.colorPopupOpen() || cb.IsOpen() {
			t.Fatalf("unmounting open ColorButton should auto-close colorPopup")
		}
	})
}

func TestColorPickerHexEditKeysHue360CompactBoundsAndCyclePart(t *testing.T) {
	t.Run("EditingHexConsumesNavigationKeys", func(t *testing.T) {
		cp := NewColorPicker(core.RGB(0x336699))
		other := &Button{Text: "Next", Width: 80, Height: 32}
		box := &VBox{Spacing: 8, Children: []Widget{cp, other}}
		root := NewRoot(box)
		root.Layout(core.Bounds{Size: core.Size{Width: 300, Height: 400}})
		root.SetFocus(cp)

		// Click hex field to enter editingHex.
		root.OnPointerDown(boundsCenter(cp.HexBounds()))
		if !cp.editingHex {
			t.Fatalf("clicking HexBounds did not enter editingHex")
		}
		origColor := cp.Color
		for _, k := range []string{"ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End", " ", "[", "]"} {
			if !root.OnKeyDown(core.KeyEvent{Key: k}) {
				t.Fatalf("editingHex did not consume %q", k)
			}
			if !cp.editingHex || root.Focused() != cp || cp.Color != origColor {
				t.Fatalf("key %q broke editingHex state: editing=%v focused=%T color=%#08x", k, cp.editingHex, root.Focused(), cp.Color)
			}
		}

		// Tab moves focus out and commits hex edit.
		if !root.OnKeyDown(core.KeyEvent{Key: "Tab"}) || root.Focused() != other {
			t.Fatalf("Tab did not move focus out of editingHex ColorPicker")
		}
		if cp.editingHex {
			t.Fatalf("editingHex should clear on Tab blur")
		}
	})

	t.Run("Hue360RightEdgeCompactBoundsAndCyclePartHex", func(t *testing.T) {
		cp := NewColorPicker(core.RGB(0xff0000))
		cp.ShowAlpha = true
		cp.Presets = []core.Color{core.RGB(0x00ff00)}
		root := NewRoot(cp)
		// Compact bounds must keep all sub-rects inside cp.bounds.
		compact := core.Bounds{Size: core.Size{Width: 160, Height: 64}}
		root.Layout(compact)
		for name, r := range map[string]core.Bounds{
			"sv":    cp.SVBounds(),
			"hue":   cp.HueBounds(),
			"alpha": cp.AlphaBounds(),
			"hex":   cp.HexBounds(),
		} {
			if !(float32(r.Origin.Y+r.Size.Height) <= float32(compact.Size.Height)+0.5) {
				t.Fatalf("compact ColorPicker %s rect %+v overflows bounds %+v", name, r, compact)
			}
		}
		// Nil-theme draw must not panic.
		d := &core.Drawing{}
		cp.draw(d, nil, WidgetState{})

		// Drag Hue bar to right edge (tx == 1.0) -> preserves h == 360.
		root.Layout(core.Bounds{Size: core.Size{Width: 260, Height: 300}})
		hb := cp.HueBounds()
		root.OnPointerDown(core.Point{X: hb.Origin.X + hb.Size.Width - 0.1, Y: hb.Origin.Y + hb.Size.Height/2})
		root.OnPointerMove(core.Point{X: hb.Origin.X + hb.Size.Width + 10, Y: hb.Origin.Y + hb.Size.Height/2})
		h, _, _, _ := cp.HSV()
		if !(math.Abs(float64(h-360)) <= 1e-2) {
			t.Fatalf("Hue at right edge = %v, want 360", h)
		}
		root.OnPointerUp(boundsCenter(hb))

		// cyclePart reaches ColorPartHex and Enter enters hex editing.
		root.SetFocus(cp)
		cp.SetActivePart(ColorPartAlpha)
		cp.cyclePart(1)
		if cp.ActivePart() != ColorPartHex {
			t.Fatalf("cyclePart(1) from Alpha = %v, want ColorPartHex", cp.ActivePart())
		}
		if !root.OnKeyDown(core.KeyEvent{Key: "Enter"}) || !cp.editingHex {
			t.Fatalf("Enter on ColorPartHex should begin hex editing")
		}
	})
}

func TestSpinBoxEditingKeysArrowEscapeBlurCommitAndTinyStep(t *testing.T) {
	leftBtn := &Button{Text: "Left", Width: 60, Height: 36}
	sb := NewSpinBox(0, 100, 1)
	sb.Value = 42
	sb.Width, sb.Height = 140, 36
	rightBtn := &Button{Text: "Right", Width: 60, Height: 36}
	row := &HBox{Spacing: 8, Children: []Widget{leftBtn, sb, rightBtn}}
	canvas := &ScreenCanvas{
		Items: []AnchoredItem{
			{Widget: row, Anchor: AnchorTopLeft, Offset: ScreenOffsetDoc{X: 10, Y: 10}, FixedWidth: 300, FixedHeight: 36},
		},
	}
	root := NewRoot(canvas)
	root.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 200}})
	root.SetFocus(sb)

	// Non-editing ArrowRight escapes focus to rightBtn instead of trapping all 4 arrows.
	if !root.OnKeyDown(core.KeyEvent{Key: "ArrowRight"}) || root.Focused() != rightBtn {
		t.Fatalf("non-editing ArrowRight did not escape SpinBox focus: focused=%T", root.Focused())
	}
	root.SetFocus(sb)
	if !root.OnKeyDown(core.KeyEvent{Key: "ArrowLeft"}) || root.Focused() != leftBtn {
		t.Fatalf("non-editing ArrowLeft did not escape SpinBox focus: focused=%T", root.Focused())
	}

	// Activate pre-fills editBuf with formatted value.
	root.SetFocus(sb)
	if !root.Activate() || !sb.editing || sb.DisplayText() != "42" {
		t.Fatalf("Activate on SpinBox: editing=%v text=%q, want true, 42", sb.editing, sb.DisplayText())
	}

	// While editing, ArrowLeft/ArrowRight/Home/End/Space are consumed without leaving edit mode or stepping.
	for _, k := range []string{"ArrowLeft", "ArrowRight", "Home", "End", " "} {
		if !root.OnKeyDown(core.KeyEvent{Key: k}) {
			t.Fatalf("SpinBox editing did not consume %q", k)
		}
		if !sb.editing || root.Focused() != sb || sb.Value != 42 {
			t.Fatalf("key %q disrupted SpinBox editing: editing=%v focused=%T value=%v", k, sb.editing, root.Focused(), sb.Value)
		}
	}

	// Type new value and click empty background -> commits and clears focus.
	root.OnKeyDown(core.KeyEvent{Key: "Backspace"})
	root.OnKeyDown(core.KeyEvent{Key: "Backspace"})
	root.OnKeyDown(core.KeyEvent{Key: "7"})
	root.OnKeyDown(core.KeyEvent{Key: "7"})
	root.OnPointerDown(core.Point{X: 350, Y: 180}) // empty background
	if sb.editing || sb.Value != 77 || root.Focused() != nil {
		t.Fatalf("empty background click did not commit & blur SpinBox: editing=%v val=%v focused=%T", sb.editing, sb.Value, root.Focused())
	}

	// Same commit & blur via OnPress on empty background.
	root.SetFocus(sb)
	root.OnKeyDown(core.KeyEvent{Key: "5"})
	root.OnKeyDown(core.KeyEvent{Key: "5"})
	root.OnPress(core.PressEvent{Position: core.Point{X: 350, Y: 180}})
	if sb.editing || sb.Value != 55 || root.Focused() != nil {
		t.Fatalf("empty background OnPress did not commit & blur SpinBox: editing=%v val=%v focused=%T", sb.editing, sb.Value, root.Focused())
	}

	// Disabled SpinBox must not commit pending edit on focus change.
	root.SetFocus(sb)
	root.OnKeyDown(core.KeyEvent{Key: "9"})
	sb.Disabled = true
	root.ClearFocus()
	if sb.Value != 55 {
		t.Fatalf("disabled SpinBox committed edit on blur: got %v, want 55", sb.Value)
	}
	sb.Disabled = false

	// Tiny step with Precision == 0 must not round back to 0, and huge value must not overflow roundForStep.
	tiny := NewSpinBox(0, 1, 1e-8)
	tiny.StepBy(1)
	if !(tiny.Value > 0) {
		t.Fatalf("tiny step rounded back to 0: %v", tiny.Value)
	}
	huge := &SpinBox{Min: 0, Max: 1e305, Step: 1, Precision: 8, Value: 1e304}
	if math.IsInf(huge.roundForStep(1e304), 0) || math.IsNaN(huge.roundForStep(1e304)) {
		t.Fatalf("roundForStep overflowed on huge value")
	}

	// Nil-theme Draw must not panic.
	d := &core.Drawing{}
	sb.draw(d, nil, WidgetState{})
}

func TestViewportScaleExpandAndImageNaNInfGuards(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	for _, vp := range []Viewport{
		{VirtualWidth: 1280, VirtualHeight: 720, WindowWidth: nan, WindowHeight: 720, ScaleMode: ScaleExpand},
		{VirtualWidth: 1280, VirtualHeight: 720, WindowWidth: inf, WindowHeight: 720, ScaleMode: ScaleExpand},
		{VirtualWidth: nan, VirtualHeight: 720, WindowWidth: 1280, WindowHeight: 720, ScaleMode: ScaleExpand},
		{VirtualWidth: 1280, VirtualHeight: ninf, WindowWidth: 1280, WindowHeight: 720, ScaleMode: ScaleExpand},
	} {
		if _, _, _, ok := vp.expandLayout(); ok {
			t.Fatalf("expandLayout accepted non-finite viewport %+v", vp)
		}
		sx, sy := vp.ScaleXY()
		if math.IsNaN(float64(sx)) || math.IsInf(float64(sx), 0) || math.IsNaN(float64(sy)) || math.IsInf(float64(sy), 0) {
			t.Fatalf("ScaleXY produced non-finite values (%v, %v) for %+v", sx, sy, vp)
		}
	}

	th := DefaultTheme()
	for _, im := range []*Image{
		{HasImage: true, Image: core.ImageSource{URI: "asset:a.png", Size: core.Size{Width: core.Points(nan), Height: 100}}, Scale: ImageScaleKeepAspect},
		{HasImage: true, Image: core.ImageSource{URI: "asset:a.png", Size: core.Size{Width: core.Points(inf), Height: 100}}, Scale: ImageScaleKeepAspectCovered},
	} {
		im.setBounds(core.Bounds{Size: core.Size{Width: 100, Height: 100}})
		d := &core.Drawing{}
		im.draw(d, &th, WidgetState{})
		// NaN/Inf image dimensions must not produce NaN/Inf draw rects.
		for _, op := range d.Ops {
			if math.IsNaN(float64(op.X)) || math.IsNaN(float64(op.Y)) || math.IsNaN(float64(op.W)) || math.IsNaN(float64(op.H)) ||
				math.IsInf(float64(op.X), 0) || math.IsInf(float64(op.W), 0) {
				t.Fatalf("Image.draw emitted non-finite op: %+v", op)
			}
		}
	}
	badBoundsImg := &Image{HasImage: true, Image: core.ImageSource{URI: "asset:a.png", Size: core.Size{Width: 100, Height: 100}}, Scale: ImageScaleKeepAspect}
	badBoundsImg.setBounds(core.Bounds{Size: core.Size{Width: core.Points(nan), Height: 100}})
	dBad := &core.Drawing{}
	badBoundsImg.draw(dBad, &th, WidgetState{})
	if len(dBad.Ops) != 0 {
		t.Fatalf("expected 0 draw ops for NaN image bounds, got %d", len(dBad.Ops))
	}
}

func TestSplitContainerOffsetModeNegativeRatioThinGrabberAndA11y(t *testing.T) {
	first := &Button{Text: "First"}
	second := &Button{Text: "Second"}

	// Negative SplitRatio clamps to 0.
	scNeg := &SplitContainer{First: first, Second: second, SplitRatio: -0.4}
	if scNeg.EffectiveRatio() != 0 {
		t.Fatalf("negative SplitRatio EffectiveRatio = %v, want 0", scNeg.EffectiveRatio())
	}

	// SetSplitOffset(0) before layout preserves offset mode on layout and drag.
	scOff := &SplitContainer{First: first, Second: second, GrabberWidth: 3}
	scOff.SetSplitOffset(0)
	th := DefaultTheme()
	scOff.layout(core.Bounds{Size: core.Size{Width: 203, Height: 100}}, &th)
	if scOff.FirstBounds().Size.Width != 0 {
		t.Fatalf("SetSplitOffset(0) before layout got FirstWidth=%v, want 0", scOff.FirstBounds().Size.Width)
	}
	scOff.StepSplit(1)
	if !scOff.offsetSet || !(scOff.SplitOffset > 0) {
		t.Fatalf("StepSplit should stay in offset mode: offsetSet=%v SplitOffset=%v", scOff.offsetSet, scOff.SplitOffset)
	}
	// Thin grabber draw should not panic and should keep grip bar inside grabberBounds.
	d := &core.Drawing{}
	scOff.draw(d, &th, WidgetState{Focused: true})

	// Accessibility canvasNodeForWidget maps *Tree, *ColorPicker, *SplitContainer.
	tree := NewTree(&TreeItem{ID: "x", Text: "NodeX"})
	tree.Select("x")
	if n, ok := canvasNodeForWidget(tree); !ok || n.Role != core.RoleListbox || n.Label != "NodeX" {
		t.Fatalf("canvasNodeForWidget(Tree) = (%+v, %v)", n, ok)
	}
	cp := NewColorPicker(core.RGB(0x112233))
	if n, ok := canvasNodeForWidget(cp); !ok || n.Role != core.RoleGroup || n.Label != "#112233" {
		t.Fatalf("canvasNodeForWidget(ColorPicker) = (%+v, %v)", n, ok)
	}
	if n, ok := canvasNodeForWidget(scOff); !ok || n.Role != core.RoleAdjustable {
		t.Fatalf("canvasNodeForWidget(SplitContainer) = (%+v, %v)", n, ok)
	}
}

func TestScreenYAMLZeroValueFieldRejectionOnUnsupportedNodes(t *testing.T) {
	fields := []string{
		"splitRatio: 0",
		"minFirst: 0",
		"minSecond: 0",
		"grabberWidth: 0",
		"collapsed: false",
		"precision: 0",
		"showAlpha: false",
		"showHex: false",
	}
	for _, f := range fields {
		yamlSrc := "version: 2\ndesignWidth: 1280\ndesignHeight: 720\nnodes:\n  - id: lbl\n    type: label\n    textKey: k\n    " + f + "\n"
		if _, err := ParseScreen([]byte(yamlSrc)); err == nil {
			t.Fatalf("expected ParseScreen to reject %q on label node", f)
		}
	}
}
