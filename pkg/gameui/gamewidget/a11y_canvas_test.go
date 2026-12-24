package gamewidget

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestBuiltScreenCanvasNodesExposeWidgetsAndDispatchActions(t *testing.T) {
	clicks := 0
	button := &Button{Text: "Play", OnClick: func() { clicks++ }, Width: 100, Height: 30}
	toggle := &Toggle{Label: "Music", Width: 100, Height: 30}
	slider := &Slider{Label: "Volume", Min: 0, Max: 1, Value: .5, Step: .1, Width: 100, Height: 30}
	progress := &ProgressBar{Label: "Loading", Min: 0, Max: 100, Value: 25, Width: 100, Height: 20}
	label := &Label{Text: "Status", Width: 100, Height: 20}
	root := NewRoot(&VBox{Children: []Widget{label, button, toggle, slider, progress}, Spacing: 4})
	screen := &BuiltScreen{Root: root, records: []builtNodeRecord{
		{doc: ScreenNodeDoc{ID: "label"}, widget: label},
		{doc: ScreenNodeDoc{ID: "button"}, widget: button},
		{doc: ScreenNodeDoc{ID: "toggle"}, widget: toggle},
		{doc: ScreenNodeDoc{ID: "slider"}, widget: slider},
		{doc: ScreenNodeDoc{ID: "progress"}, widget: progress},
	}}
	root.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 240}})

	nodes := screen.CanvasNodes()
	if len(nodes) != 5 {
		t.Fatalf("CanvasNodes len = %d, want 5", len(nodes))
	}
	for i := 1; i < len(nodes); i++ {
		if !(nodes[i-1].Bounds.Origin.Y <= nodes[i].Bounds.Origin.Y) {
			t.Fatalf("nodes are not ordered top-to-bottom: %#v", nodes)
		}
	}
	byID := make(map[string]core.CanvasNode, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
	}
	if byID["label"].Role != core.RoleText || byID["label"].Label != "Status" {
		t.Fatalf("label node = %#v", byID["label"])
	}
	if byID["button"].Role != core.RoleButton || !byID["button"].HasAction(core.ActionActivate) {
		t.Fatalf("button node = %#v", byID["button"])
	}
	if byID["toggle"].Role != core.RoleCheckbox || byID["toggle"].Checked != core.CheckedFalse {
		t.Fatalf("toggle node = %#v", byID["toggle"])
	}
	if byID["slider"].Role != core.RoleAdjustable || byID["slider"].Value != .5 || byID["slider"].Min != 0 || byID["slider"].Max != 1 {
		t.Fatalf("slider node = %#v", byID["slider"])
	}
	if byID["progress"].Role != core.RoleProgressBar || byID["progress"].Value != 25 {
		t.Fatalf("progress node = %#v", byID["progress"])
	}

	if !screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "button", Action: core.ActionActivate}) || clicks != 1 {
		t.Fatalf("button activation: handled=%v clicks=%d", clicks != 0, clicks)
	}
	if !screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "toggle", Action: core.ActionActivate}) || !toggle.Checked {
		t.Fatalf("toggle activation: checked=%v", toggle.Checked)
	}
	if !screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "slider", Action: core.ActionIncrement}) || slider.Value != .6 {
		t.Fatalf("slider increment: value=%v", slider.Value)
	}
	if !screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "slider", Action: core.ActionDecrement, Value: .2, HasValue: true}) || slider.Value != .2 {
		t.Fatalf("slider set value: value=%v", slider.Value)
	}
	if screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "missing", Action: core.ActionActivate}) {
		t.Fatal("missing node was handled")
	}
}

func TestBuiltScreenCanvasNodesMapViewportBoundsAndRespectHiddenAncestors(t *testing.T) {
	resumeClicks := 0
	jumpClicks := 0
	doc := &ScreenDoc{
		Version:      1,
		DesignWidth:  640,
		DesignHeight: 360,
		Nodes: []ScreenNodeDoc{
			{
				ID:     "hud_row",
				Type:   NodeHBox,
				Anchor: AnchorTopLeft,
				Offset: &ScreenOffsetDoc{X: 10, Y: 20},
				Children: []ScreenNodeDoc{
					{ID: "hp_bar", Type: NodeImageProgress, Width: 100, Height: 16, Min: 0, Max: 100, Value: 75},
					{ID: "empty_label", Type: NodeLabel, Width: 40, Height: 16},
					{ID: "jump_btn", Type: NodeTouchButton, TextKey: "Jump", Width: 60, Height: 24},
				},
			},
			{
				ID:     "pause_menu",
				Type:   NodeVBox,
				Anchor: AnchorCenter,
				Children: []ScreenNodeDoc{
					{ID: "paused_title", Type: NodeLabel, TextKey: "Paused", Width: 120, Height: 20},
					{ID: "resume_btn", Type: NodeButton, TextKey: "Resume", Width: 120, Height: 30},
				},
			},
		},
	}
	screen, err := BuildScreen(doc, ScreenBuildOptions{
		OnClick: map[string]func(){
			"resume_btn": func() { resumeClicks++ },
			"jump_btn":   func() { jumpClicks++ },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}

	// Lay out in a 1280x960 canvas offset by (15, 25): 640x360 fits at 2x scale with 120pt vertical letterbox bars.
	canvasBounds := core.Bounds{
		Origin: core.Point{X: 15, Y: 25},
		Size:   core.Size{Width: 1280, Height: 960},
	}
	screen.Layout(canvasBounds)

	nodes := screen.CanvasNodes()
	if len(nodes) != 4 {
		t.Fatalf("CanvasNodes len = %d, want 4 (%#v)", len(nodes), nodes)
	}
	// Top row (hp_bar left of jump_btn) comes before centered pause_menu (paused_title above resume_btn).
	wantOrder := []string{"hp_bar", "jump_btn", "paused_title", "resume_btn"}
	for i, wantID := range wantOrder {
		if nodes[i].ID != wantID {
			t.Fatalf("nodes[%d].ID = %q, want %q (all=%#v)", i, nodes[i].ID, wantID, nodes)
		}
	}

	// Verify Viewport transform: virtual (10, 20, 100, 16) -> window (20, 120+40, 200, 32) + root origin (15, 25) = (35, 185, 200, 32).
	hp := nodes[0]
	if hp.Role != core.RoleProgressBar || hp.Value != 75 || hp.Min != 0 || hp.Max != 100 {
		t.Fatalf("hp_bar node = %#v", hp)
	}
	wantHPBounds := core.Bounds{
		Origin: core.Point{X: 35, Y: 185},
		Size:   core.Size{Width: 200, Height: 32},
	}
	if hp.Bounds != wantHPBounds {
		t.Fatalf("hp_bar Bounds = %+v, want %+v", hp.Bounds, wantHPBounds)
	}
	if !screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "jump_btn", Action: core.ActionActivate}) || jumpClicks != 1 {
		t.Fatalf("jump_btn activation: clicks=%d", jumpClicks)
	}

	// Hiding the pause_menu ancestor hides its descendants from both CanvasNodes and actions.
	screen.SetHidden("pause_menu", true)
	screen.Layout(canvasBounds)
	nodes = screen.CanvasNodes()
	if len(nodes) != 2 || nodes[0].ID != "hp_bar" || nodes[1].ID != "jump_btn" {
		t.Fatalf("CanvasNodes after hiding pause_menu = %#v", nodes)
	}
	if screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "resume_btn", Action: core.ActionActivate}) || resumeClicks != 0 {
		t.Fatalf("hidden ancestor button was activated: clicks=%d", resumeClicks)
	}

	// Unhiding restores descendants.
	screen.SetHidden("pause_menu", false)
	screen.Layout(canvasBounds)
	if !screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "resume_btn", Action: core.ActionActivate}) || resumeClicks != 1 {
		t.Fatalf("unhidden button activation: clicks=%d", resumeClicks)
	}
}

func TestBuiltScreenCanvasNodesRespectDisabledState(t *testing.T) {
	clicks := 0
	btn := &Button{Text: "Locked", Disabled: true, OnClick: func() { clicks++ }, Width: 100, Height: 30}
	toggle := &Toggle{Label: "Hardcore", Disabled: true, Checked: true, Width: 100, Height: 30}
	slider := &Slider{Label: "Gamma", Disabled: true, Min: 0, Max: 1, Value: .5, Step: .1, Width: 100, Height: 30}
	root := NewRoot(&VBox{Children: []Widget{btn, toggle, slider}})
	screen := &BuiltScreen{Root: root, records: []builtNodeRecord{
		{doc: ScreenNodeDoc{ID: "btn"}, widget: btn},
		{doc: ScreenNodeDoc{ID: "toggle"}, widget: toggle},
		{doc: ScreenNodeDoc{ID: "slider"}, widget: slider},
	}}
	root.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 240}})

	for _, node := range screen.CanvasNodes() {
		if !node.Disabled {
			t.Fatalf("node %q Disabled = false, want true", node.ID)
		}
		if node.EffectiveActions() != 0 {
			t.Fatalf("disabled node %q exposed actions %v", node.ID, node.ActionList())
		}
	}
	if screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "btn", Action: core.ActionActivate}) || clicks != 0 {
		t.Fatalf("disabled button was activated: clicks=%d", clicks)
	}
	if screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "toggle", Action: core.ActionActivate}) || !toggle.Checked {
		t.Fatalf("disabled toggle changed state: checked=%v", toggle.Checked)
	}
	if screen.HandleCanvasAccessibilityAction(core.CanvasActionEvent{NodeID: "slider", Action: core.ActionIncrement, Value: .9, HasValue: true}) || slider.Value != .5 {
		t.Fatalf("disabled slider changed value: value=%v", slider.Value)
	}
}
