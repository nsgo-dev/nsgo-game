package gamewidget_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type customProbe struct {
	drawn       []core.Bounds
	states      []gamewidget.WidgetState
	focusable   bool
	hitLeft     bool
	events      []gamewidget.PointerEvent
	navActions  []gamewidget.NavAction
	captureDown bool
	consumeNav  map[gamewidget.NavAction]bool
}

func (p *customProbe) Measure(gamewidget.MeasureContext) core.Size {
	return core.Size{Width: 40, Height: 30}
}

func (p *customProbe) Draw(_ *core.Drawing, b core.Bounds, st gamewidget.WidgetState, _ *gamewidget.Theme) {
	p.drawn = append(p.drawn, b)
	p.states = append(p.states, st)
}

type focusableProbe struct{ customProbe }

func (p *focusableProbe) Focusable() bool { return p.focusable }

type hitProbe struct{ customProbe }

func (p *hitProbe) HitTest(pt core.Point) bool {
	return pt.X < 20
}

type interactiveProbe struct {
	customProbe
}

func (p *interactiveProbe) OnPointer(ev gamewidget.PointerEvent) bool {
	p.events = append(p.events, ev)
	if ev.Kind == gamewidget.PointerDown {
		return p.captureDown
	}
	return true
}

func (p *interactiveProbe) OnNav(a gamewidget.NavAction) bool {
	p.navActions = append(p.navActions, a)
	return p.consumeNav[a]
}

type circleHitProbe struct {
	interactiveProbe
	radius float32
}

func (p *circleHitProbe) Measure(gamewidget.MeasureContext) core.Size {
	return core.Size{Width: core.Points(p.radius * 2), Height: core.Points(p.radius * 2)}
}

func (p *circleHitProbe) HitTest(pt core.Point) bool {
	dx := float32(pt.X) - p.radius
	dy := float32(pt.Y) - p.radius
	return dx*dx+dy*dy <= p.radius*p.radius
}

type pointerOnlyProbe struct {
	interactiveProbe
}

func (p *pointerOnlyProbe) Focusable() bool { return false }

func TestCustomWidgetMeasuresLaysOutAndDraws(t *testing.T) {
	p := &customProbe{}
	c := &gamewidget.Custom{Impl: p, MinWidth: 50}
	root := gamewidget.NewRoot(&gamewidget.HBox{Children: []gamewidget.Widget{c}})
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			Style: core.Style{Width: core.Pt(200), Height: core.Pt(100)},
			Draw: func(d *core.Drawing, size core.Size) {
				root.Draw(d, core.Bounds{Size: size})
			},
		}
	})
	b := c.Bounds()
	if b.Size.Width != 50 || b.Size.Height == 0 {
		t.Fatalf("bounds = %v, want the measured size widened to MinWidth 50", b)
	}
	if len(p.drawn) == 0 || p.drawn[len(p.drawn)-1] != b {
		t.Fatalf("drawn = %v, want the laid-out bounds %v", p.drawn, b)
	}
}

func TestCustomWidgetFocusAndHitTesting(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 200, Height: 100}}

	plain := &gamewidget.Custom{Impl: &customProbe{}, Width: 40, Height: 30}
	root := gamewidget.NewRoot(plain)
	root.Layout(bounds)
	if !root.FocusNext() || root.Focused() != gamewidget.Widget(plain) {
		t.Fatal("a custom widget without Focusable should take focus")
	}

	off := &gamewidget.Custom{Impl: &focusableProbe{}, Width: 40, Height: 30}
	root = gamewidget.NewRoot(off)
	root.Layout(bounds)
	if root.FocusNext() {
		t.Fatal("Focusable() false should keep the widget out of focus order")
	}

	empty := &gamewidget.Custom{Width: 40, Height: 30}
	root = gamewidget.NewRoot(empty)
	root.Layout(bounds)
	if root.FocusNext() {
		t.Fatal("a custom widget without Impl should not take focus")
	}

	hit := &gamewidget.Custom{Impl: &hitProbe{}, Width: 40, Height: 30}
	root = gamewidget.NewRoot(hit)
	root.Layout(bounds)
	origin := hit.Bounds().Origin
	if root.HitTest(core.Point{X: 10, Y: origin.Y + 5}) != gamewidget.Widget(hit) {
		t.Fatal("HitTest true should hit the widget")
	}
	if root.HitTest(core.Point{X: 30, Y: origin.Y + 5}) != nil {
		t.Fatal("HitTest false should miss the widget inside its bounds")
	}
}

func TestCustomWidgetPointerStatesHitTestAndNav(t *testing.T) {
	probe := &circleHitProbe{
		interactiveProbe: interactiveProbe{
			customProbe: customProbe{
				captureDown: true,
				consumeNav: map[gamewidget.NavAction]bool{
					gamewidget.NavLeft:    true,
					gamewidget.NavRight:   true,
					gamewidget.NavConfirm: true,
				},
			},
		},
		radius: 25,
	}
	slot := &gamewidget.Custom{Impl: probe, Align: gamewidget.AlignStart}
	nextBtn := &gamewidget.Button{Text: "Next", Width: 60, Height: 30}
	slot.Nav = gamewidget.NavOverrides{Down: nextBtn}

	panel := &gamewidget.Panel{
		Padding: core.Edges{Left: 40, Top: 30, Right: 10, Bottom: 10},
		Align:   gamewidget.AlignStart,
		Child: &gamewidget.VBox{
			Spacing:  12,
			Children: []gamewidget.Widget{slot, nextBtn},
		},
	}

	var drawnStates []gamewidget.WidgetState
	root := gamewidget.NewRoot(panel)
	nav := gamewidget.NewSpatialNavigator(root)

	drawFrame := func() {
		probe.states = nil
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return core.Canvas{
				Style: core.Style{Width: core.Pt(200), Height: core.Pt(160)},
				Draw: func(d *core.Drawing, size core.Size) {
					root.Draw(d, core.Bounds{Size: size})
				},
			}
		})
		drawnStates = append([]gamewidget.WidgetState(nil), probe.states...)
	}

	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 160}})
	sb := slot.Bounds()
	if sb.Origin.X != 40 || sb.Origin.Y != 30 || sb.Size.Width != 50 || sb.Size.Height != 50 {
		t.Fatalf("slot bounds = %+v, want origin (40,30) size (50,50)", sb)
	}

	// Non-rectangular HitTester receives local coordinates relative to Bounds().Origin.
	// Corner (42, 32) -> local (2, 2), distance from (25, 25) is > 25 -> miss.
	if root.HitTest(core.Point{X: 42, Y: 32}) != nil {
		t.Fatal("corner outside circle HitTest should miss")
	}
	// Center (65, 55) -> local (25, 25) -> hit.
	if root.HitTest(core.Point{X: 65, Y: 55}) != gamewidget.Widget(slot) {
		t.Fatal("center inside circle HitTest should hit slot")
	}

	// Hover reports Hovered state and delivers PointerMove in local points.
	if !root.OnPointerMove(core.Point{X: 60, Y: 50}) {
		t.Fatal("OnPointerMove over slot returned false")
	}
	drawFrame()
	if len(drawnStates) == 0 || !drawnStates[len(drawnStates)-1].Hovered {
		t.Fatalf("expected Hovered state during hover, got %+v", drawnStates)
	}
	if len(probe.events) == 0 || probe.events[len(probe.events)-1] != (gamewidget.PointerEvent{
		Kind:     gamewidget.PointerMove,
		Position: core.Point{X: 20, Y: 20},
	}) {
		t.Fatalf("hover PointerEvent = %+v, want local (20,20)", probe.events)
	}

	// Press down focuses and sets Pressed + Focused + Hovered; dragging outside keeps capture.
	if !root.OnPointerDown(core.Point{X: 65, Y: 55}) {
		t.Fatal("OnPointerDown over slot returned false")
	}
	drawFrame()
	lastSt := drawnStates[len(drawnStates)-1]
	if !lastSt.Pressed || !lastSt.Hovered || !lastSt.Focused {
		t.Fatalf("expected Pressed+Hovered+Focused state, got %+v", lastSt)
	}
	if !root.OnPointerMove(core.Point{X: 10, Y: 55}) {
		t.Fatal("captured drag outside bounds returned false")
	}
	if !root.OnPointerUp(core.Point{X: 10, Y: 55}) {
		t.Fatal("captured OnPointerUp outside bounds returned false")
	}
	wantEvents := []gamewidget.PointerEvent{
		{Kind: gamewidget.PointerMove, Position: core.Point{X: 20, Y: 20}},
		{Kind: gamewidget.PointerDown, Position: core.Point{X: 25, Y: 25}},
		{Kind: gamewidget.PointerMove, Position: core.Point{X: -30, Y: 25}},
		{Kind: gamewidget.PointerUp, Position: core.Point{X: -30, Y: 25}},
	}
	if len(probe.events) != len(wantEvents) {
		t.Fatalf("events = %+v, want %+v", probe.events, wantEvents)
	}
	for i := range wantEvents {
		if probe.events[i] != wantEvents[i] {
			t.Fatalf("event[%d] = %+v, want %+v", i, probe.events[i], wantEvents[i])
		}
	}

	// TouchCancel delivers PointerCancel to active pointer interaction.
	probe.events = nil
	if !root.OnTouch(core.TouchEvent{
		Phase:   core.TouchStart,
		Time:    10 * time.Millisecond,
		Touches: []core.Touch{{ID: 1, Position: core.Point{X: 65, Y: 55}, Changed: true}},
	}) {
		t.Fatal("TouchStart over slot returned false")
	}
	if !root.OnTouch(core.TouchEvent{
		Phase: core.TouchCancel,
		Time:  20 * time.Millisecond,
	}) {
		t.Fatal("TouchCancel returned false")
	}
	if len(probe.events) != 2 || probe.events[1].Kind != gamewidget.PointerCancel {
		t.Fatalf("TouchCancel events = %+v, want Down then Cancel", probe.events)
	}

	// SpatialNavigator focuses slot; NavHandler consumes Left/Right/Confirm and lets Down fall through to NavOverrides.
	nav.SetFocus(slot)
	probe.navActions = nil
	if !nav.HandleAction(gamewidget.NavLeft) || nav.Focused() != gamewidget.Widget(slot) {
		t.Fatalf("NavLeft should be consumed internally; focused = %v", nav.Focused())
	}
	if !nav.HandleAction(gamewidget.NavRight) || nav.Focused() != gamewidget.Widget(slot) {
		t.Fatalf("NavRight should be consumed internally; focused = %v", nav.Focused())
	}
	if !nav.HandleAction(gamewidget.NavConfirm) {
		t.Fatal("NavConfirm should be consumed by NavHandler")
	}
	if !nav.HandleAction(gamewidget.NavDown) || nav.Focused() != gamewidget.Widget(nextBtn) {
		t.Fatalf("unconsumed NavDown should move focus via Nav override to nextBtn; focused = %v", nav.Focused())
	}
	wantNav := []gamewidget.NavAction{gamewidget.NavLeft, gamewidget.NavRight, gamewidget.NavConfirm, gamewidget.NavDown}
	if len(probe.navActions) != len(wantNav) {
		t.Fatalf("navActions = %v, want %v", probe.navActions, wantNav)
	}
	for i := range wantNav {
		if probe.navActions[i] != wantNav[i] {
			t.Fatalf("navActions[%d] = %v, want %v", i, probe.navActions[i], wantNav[i])
		}
	}

	// Disabled custom widget reports Disabled state and rejects focus and pointer input.
	slot.Disabled = true
	drawFrame()
	if !drawnStates[len(drawnStates)-1].Disabled {
		t.Fatalf("expected Disabled state, got %+v", drawnStates[len(drawnStates)-1])
	}
	if root.HitTest(core.Point{X: 65, Y: 55}) != nil {
		t.Fatal("disabled custom widget must not hit-test")
	}

	// Pointer-only non-focusable custom widget receives pointer events without taking focus.
	po := &pointerOnlyProbe{interactiveProbe: interactiveProbe{customProbe: customProbe{captureDown: true}}}
	poWidget := &gamewidget.Custom{Impl: po, Width: 60, Height: 40}
	poRoot := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{poWidget}})
	poRoot.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 100}})
	if poRoot.FocusNext() {
		t.Fatal("non-focusable pointer-only custom widget must not enter focus order")
	}
	if !poRoot.OnPointerDown(core.Point{X: 15, Y: 15}) || !poRoot.OnPointerUp(core.Point{X: 15, Y: 15}) {
		t.Fatal("non-focusable PointerHandler should still handle pointer events")
	}
	if poRoot.Focused() != nil || len(po.events) != 2 {
		t.Fatalf("focused = %v, events = %+v, want nil focus and 2 pointer events", poRoot.Focused(), po.events)
	}
}

func TestCustomContainerRadialLayoutAndSpatialNavigation(t *testing.T) {
	buttons := make([]*gamewidget.Button, 4)
	children := make([]gamewidget.Widget, 4)
	for i := range buttons {
		buttons[i] = &gamewidget.Button{Text: string(rune('A' + i))}
		children[i] = buttons[i]
	}

	// Arrange 4 buttons on a circle: 0=East, 1=South, 2=West, 3=North.
	var cc *gamewidget.CustomContainer
	cc = &gamewidget.CustomContainer{
		Width:    240,
		Height:   240,
		Children: children,
		Layout: func(b core.Bounds, kids []gamewidget.Widget) {
			cx := float32(b.Origin.X) + float32(b.Size.Width)/2
			cy := float32(b.Origin.Y) + float32(b.Size.Height)/2
			radius := float32(80)
			for i, ch := range kids {
				sz := cc.MeasureChild(ch)
				w, h := float32(sz.Width), float32(sz.Height)
				angle := float64(i) * (math.Pi / 2)
				x := cx + radius*float32(math.Cos(angle)) - w/2
				y := cy + radius*float32(math.Sin(angle)) - h/2
				gamewidget.SetWidgetBounds(ch, core.Bounds{
					Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
					Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
				})
			}
		},
	}

	root := gamewidget.NewRoot(cc)
	root.Layout(core.Bounds{Size: core.Size{Width: 240, Height: 240}})

	// Verify circular placement around (120, 120) with radius 80.
	centerOf := func(b core.Bounds) (float32, float32) {
		return float32(b.Origin.X) + float32(b.Size.Width)/2, float32(b.Origin.Y) + float32(b.Size.Height)/2
	}
	eastX, eastY := centerOf(buttons[0].Bounds())
	southX, southY := centerOf(buttons[1].Bounds())
	westX, westY := centerOf(buttons[2].Bounds())
	northX, northY := centerOf(buttons[3].Bounds())
	if !(math.Abs(float64(eastX-200)) <= 1) || !(math.Abs(float64(eastY-120)) <= 1) {
		t.Fatalf("east center = (%v,%v), want ~(200,120)", eastX, eastY)
	}
	if !(math.Abs(float64(southX-120)) <= 1) || !(math.Abs(float64(southY-200)) <= 1) {
		t.Fatalf("south center = (%v,%v), want ~(120,200)", southX, southY)
	}
	if !(math.Abs(float64(westX-40)) <= 1) || !(math.Abs(float64(westY-120)) <= 1) {
		t.Fatalf("west center = (%v,%v), want ~(40,120)", westX, westY)
	}
	if !(math.Abs(float64(northX-120)) <= 1) || !(math.Abs(float64(northY-40)) <= 1) {
		t.Fatalf("north center = (%v,%v), want ~(120,40)", northX, northY)
	}

	nav := gamewidget.NewSpatialNavigator(root)
	nav.SetFocus(buttons[3]) // North
	if !nav.HandleAction(gamewidget.NavDown) || nav.Focused() != gamewidget.Widget(buttons[1]) {
		t.Fatalf("NavDown from North = %v, want South (button 1)", nav.Focused())
	}
	if !nav.HandleAction(gamewidget.NavLeft) || nav.Focused() != gamewidget.Widget(buttons[2]) {
		t.Fatalf("NavLeft from South = %v, want West (button 2)", nav.Focused())
	}
	if !nav.HandleAction(gamewidget.NavRight) || nav.Focused() != gamewidget.Widget(buttons[0]) {
		t.Fatalf("NavRight from West = %v, want East (button 0)", nav.Focused())
	}
	if !nav.HandleAction(gamewidget.NavUp) || nav.Focused() != gamewidget.Widget(buttons[3]) {
		t.Fatalf("NavUp from East = %v, want North (button 3)", nav.Focused())
	}
}

func TestCustomScreenNodeBuildCheckAndRoundTrip(t *testing.T) {
	yamlSrc := `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v1.json
version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: radar
    type: custom
    kind: minimap
    anchor: top_right
    offset:
      x: 16
      "y": 40
    width: 64
    height: 64
    focusOrder: 2
  - id: slot
    type: custom
    kind: inventory_slot
    anchor: bottom_center
    offset:
      "y": 24
    width: 48
    height: 48
    focusOrder: 1
`
	doc, err := gamewidget.ParseScreen([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	encoded, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen: %v", err)
	}
	if string(encoded) != yamlSrc {
		t.Fatalf("EncodeScreen round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, yamlSrc)
	}

	// Invalid custom node documents are refused.
	for name, bad := range map[string]string{
		"missing kind":    "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: r\n    type: custom\n",
		"kind on label":   "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: r\n    type: label\n    kind: minimap\n",
		"custom children": "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: r\n    type: custom\n    kind: minimap\n    children:\n      - id: c\n        type: color_rect\n",
	} {
		if _, err := gamewidget.ParseScreen([]byte(bad)); err == nil {
			t.Errorf("%s: ParseScreen accepted invalid YAML", name)
		}
	}

	// BuildScreen refuses unregistered kind and names registered ones.
	_, err = gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Custom: map[string]func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget{
			"minimap": func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget { return &customProbe{} },
		},
	})
	if err == nil {
		t.Fatal("BuildScreen accepted unregistered custom kind inventory_slot")
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("error type = %T, want *loaderr.Error (%v)", err, err)
	}
	if le.Field != "Custom.inventory_slot" || !strings.Contains(err.Error(), `"minimap"`) {
		t.Fatalf("unexpected loaderr: %+v", le)
	}

	// BuildScreen succeeds when all kinds are registered, passing ScreenNodeDoc and wiring FocusOrder.
	var builtKinds []string
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Custom: map[string]func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget{
			"minimap": func(n gamewidget.ScreenNodeDoc) gamewidget.CustomWidget {
				builtKinds = append(builtKinds, n.ID+":"+n.Kind)
				return &customProbe{}
			},
			"inventory_slot": func(n gamewidget.ScreenNodeDoc) gamewidget.CustomWidget {
				builtKinds = append(builtKinds, n.ID+":"+n.Kind)
				return &customProbe{}
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	if len(builtKinds) != 2 || builtKinds[0] != "radar:minimap" || builtKinds[1] != "slot:inventory_slot" {
		t.Fatalf("builtKinds = %v, want [radar:minimap slot:inventory_slot]", builtKinds)
	}
	if _, ok := built.Widget("radar").(*gamewidget.Custom); !ok {
		t.Fatalf("radar widget = %T, want *gamewidget.Custom", built.Widget("radar"))
	}
	if len(built.FocusOrder) != 2 || built.FocusOrder[0] != built.Widget("slot") || built.FocusOrder[1] != built.Widget("radar") {
		t.Fatalf("FocusOrder = %v, want [slot, radar]", built.FocusOrder)
	}

	// CheckScreen reports IssueUnknownCustomKind when Custom map omits a kind.
	issues := gamewidget.CheckScreen(doc, gamewidget.ScreenCheckOptions{
		Custom: map[string]func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget{
			"minimap": func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget { return &customProbe{} },
		},
	})
	var foundUnknown bool
	for _, iss := range issues {
		if iss.Code == gamewidget.IssueUnknownCustomKind && iss.NodeID == "slot" && strings.Contains(iss.Message, "inventory_slot") {
			foundUnknown = true
		}
	}
	if !foundUnknown {
		t.Fatalf("CheckScreen did not report IssueUnknownCustomKind for slot: %+v", issues)
	}
}

func TestCustomWidgetPointerEdgeCases(t *testing.T) {
	// 1. Hiding an ancestor container cancels a captured non-focusable PointerHandler and clears hover.
	po := &pointerOnlyProbe{interactiveProbe: interactiveProbe{customProbe: customProbe{captureDown: true}}}
	poWidget := &gamewidget.Custom{Impl: po, Width: 60, Height: 40}
	box := &gamewidget.VBox{Children: []gamewidget.Widget{poWidget}}
	root := gamewidget.NewRoot(box)
	root.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 100}})

	if !root.OnPointerDown(core.Point{X: 15, Y: 15}) {
		t.Fatal("OnPointerDown over pointer-only widget returned false")
	}
	if root.Hovered() != gamewidget.Widget(poWidget) || root.Pressed() != gamewidget.Widget(poWidget) {
		t.Fatalf("hovered=%v pressed=%v, want poWidget", root.Hovered(), root.Pressed())
	}
	box.Hidden = true
	root.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 100}})
	if root.Hovered() != nil || root.Pressed() != nil {
		t.Fatalf("after hiding ancestor: hovered=%v pressed=%v, want nil", root.Hovered(), root.Pressed())
	}
	if len(po.events) != 2 || po.events[1].Kind != gamewidget.PointerCancel {
		t.Fatalf("after hiding ancestor: events=%+v, want PointerDown then PointerCancel", po.events)
	}

	// 2. Non-captured focusable PointerHandler released outside its bounds receives PointerCancel.
	nonCap := &interactiveProbe{customProbe: customProbe{captureDown: false}}
	w := &gamewidget.Custom{Impl: nonCap, Width: 40, Height: 30}
	root2 := gamewidget.NewRoot(&gamewidget.VBox{Align: gamewidget.AlignStart, Children: []gamewidget.Widget{w}})
	root2.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 100}})
	if !root2.OnPointerDown(core.Point{X: 10, Y: 10}) {
		t.Fatal("OnPointerDown returned false")
	}
	if !root2.OnPointerUp(core.Point{X: 90, Y: 90}) {
		t.Fatal("OnPointerUp outside returned false")
	}
	if len(nonCap.events) != 2 || nonCap.events[0].Kind != gamewidget.PointerDown || nonCap.events[1].Kind != gamewidget.PointerCancel {
		t.Fatalf("release outside without capture: events=%+v, want Down then Cancel", nonCap.events)
	}

	// 3. Transparent CustomContainer on a non-modal Layer passes through clicks in its empty interior.
	var baseClicks int
	baseBtn := &gamewidget.Button{Text: "Base", Width: 100, Height: 100, OnClick: func() { baseClicks++ }}
	baseRoot := gamewidget.NewRoot(baseBtn)
	baseRoot.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})

	overlayBtn := &gamewidget.Button{Text: "Edge", Width: 30, Height: 30}
	cc := &gamewidget.CustomContainer{
		Width:    160,
		Height:   160,
		Children: []gamewidget.Widget{overlayBtn},
		Layout: func(b core.Bounds, kids []gamewidget.Widget) {
			gamewidget.SetWidgetBounds(kids[0], core.Bounds{
				Origin: core.Point{X: b.Origin.X + 120, Y: b.Origin.Y + 120},
				Size:   core.Size{Width: 30, Height: 30},
			})
		},
	}
	overlayRoot := gamewidget.NewRoot(cc)
	overlayRoot.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})

	layers := gamewidget.NewLayers(baseRoot)
	layers.Push(overlayRoot, gamewidget.LayerOptions{Modal: false})
	layers.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})

	// Click at (20, 20): inside CustomContainer's bounds (160x160) and baseBtn (100x100), outside overlayBtn.
	layers.OnPointerDown(core.Point{X: 20, Y: 20})
	layers.OnPointerUp(core.Point{X: 20, Y: 20})
	if baseClicks != 1 {
		t.Fatalf("baseClicks = %d, want 1 pass-through click through transparent CustomContainer", baseClicks)
	}
}
