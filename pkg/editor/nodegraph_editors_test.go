package editor_test

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func newTestProjectEditor(t *testing.T) (*editor.Editor, string) {
	t.Helper()
	dir := t.TempDir()
	gameYAML := "version: 2\nname: GraphTest\nid: dev.example.graphtest\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatalf("write game.yaml: %v", err)
	}
	sceneDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(sceneDir, 0o755); err != nil {
		t.Fatalf("mkdir scenes: %v", err)
	}
	sceneYAML := "version: 1\nname: Main\nvirtualWidth: 320\nvirtualHeight: 180\nlayers:\n  - name: main\n"
	if err := os.WriteFile(filepath.Join(sceneDir, "main.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
		t.Fatalf("write main.scene.yaml: %v", err)
	}
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	if err := ed.OpenProject(filepath.Join(dir, "game.yaml")); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	return ed, dir
}

func makeMinimalGLTFDocWithClips(clips ...string) *gltf.Document {
	idRot := math3d.QuatIdentity()
	one := math3d.Vec3One()
	doc := &gltf.Document{
		Nodes: []gltf.Node{
			{Name: "Root", Parent: -1, Children: []int{1}, Rotation: idRot, Scale: one},
			{Name: "Spine", Parent: 0, Children: []int{2}, Translation: math3d.Vec3{Y: 1}, Rotation: idRot, Scale: one},
			{Name: "Head", Parent: 1, Translation: math3d.Vec3{Y: 1}, Rotation: idRot, Scale: one},
		},
		Skins: []gltf.Skin{
			{Name: "Armature", Skeleton: 0, Joints: []int{0, 1, 2}},
		},
	}
	for _, name := range clips {
		doc.Animations = append(doc.Animations, gltf.Animation{
			Name:     name,
			Duration: 1.0,
			Channels: []gltf.AnimationChannel{
				{
					TargetNode:    1,
					Path:          gltf.PathTranslation,
					Interpolation: gltf.InterpolationLinear,
					Times:         []float32{0, 1},
					Values:        []float32{0, 1, 0, 0, 1.2, 0},
					Stride:        3,
				},
			},
		})
	}
	return doc
}

func TestNodeGraphCanvasPanZoomSelectDragWireMinimapLayout(t *testing.T) {
	model := &editor.NodeGraphModel{
		LayoutDir:       editor.GraphLayoutLeftToRight,
		AllowCycles:     false,
		AllowDuplicates: false,
		AllowSelfLoops:  false,
		Nodes: []editor.GraphNode{
			{
				ID:      "a",
				Title:   "A",
				Entry:   true,
				W:       160,
				H:       70,
				Inputs:  []editor.GraphPort{{ID: "in", Dir: editor.GraphPortIn, Kind: "flow", Multi: true}},
				Outputs: []editor.GraphPort{{ID: "out", Dir: editor.GraphPortOut, Kind: "flow", Multi: true}},
			},
			{
				ID:      "b",
				Title:   "B",
				W:       160,
				H:       70,
				Inputs:  []editor.GraphPort{{ID: "in", Dir: editor.GraphPortIn, Kind: "flow", Multi: true}},
				Outputs: []editor.GraphPort{{ID: "out", Dir: editor.GraphPortOut, Kind: "flow", Multi: false}},
			},
			{
				ID:      "c",
				Title:   "C",
				W:       160,
				H:       70,
				Inputs:  []editor.GraphPort{{ID: "in", Dir: editor.GraphPortIn, Kind: "flow", Multi: true}, {ID: "alt", Dir: editor.GraphPortIn, Kind: "other", Multi: true}},
				Outputs: []editor.GraphPort{{ID: "out", Dir: editor.GraphPortOut, Kind: "flow", Multi: true}},
			},
		},
		Edges: []editor.GraphEdge{
			{ID: "e1", FromNode: "a", FromPort: "out", ToNode: "b", ToPort: "in"},
		},
	}

	// Deterministic auto-layout (both left-to-right and top-down).
	pos1 := editor.AutoLayoutGraph(model)
	pos2 := editor.AutoLayoutGraph(model)
	if len(pos1) != 3 || pos1["a"] != pos2["a"] || pos1["b"] != pos2["b"] || pos1["c"] != pos2["c"] {
		t.Fatalf("AutoLayoutGraph not deterministic: %v vs %v", pos1, pos2)
	}
	if !(pos1["b"].X > pos1["a"].X) {
		t.Fatalf("expected left-to-right b.X > a.X, got a=%v b=%v", pos1["a"], pos1["b"])
	}
	model.LayoutDir = editor.GraphLayoutTopDown
	posTD := editor.AutoLayoutGraph(model)
	if !(posTD["b"].Y > posTD["a"].Y) {
		t.Fatalf("expected top-down b.Y > a.Y, got a=%v b=%v", posTD["a"], posTD["b"])
	}
	model.LayoutDir = editor.GraphLayoutLeftToRight
	editor.ApplyGraphPositions(model, pos1)

	canvas := editor.NewNodeGraphCanvas()
	canvas.FitAll(model, 800, 400)
	if !(canvas.Zoom >= canvas.MinZoom) || !(canvas.Zoom <= canvas.MaxZoom) {
		t.Fatalf("FitAll zoom out of bounds: %v", canvas.Zoom)
	}

	// Pan and cursor-centered Zoom clamp.
	beforePanX, beforePanY := canvas.PanX, canvas.PanY
	canvas.PanBy(24, -12)
	if canvas.PanX != beforePanX+24 || canvas.PanY != beforePanY-12 {
		t.Fatalf("PanBy failed: got (%v,%v)", canvas.PanX, canvas.PanY)
	}
	cursorSX, cursorSY := float32(300), float32(180)
	anchorWX, anchorWY := canvas.ScreenToWorld(cursorSX, cursorSY)
	canvas.ZoomAt(1.5, cursorSX, cursorSY)
	afterWX, afterWY := canvas.ScreenToWorld(cursorSX, cursorSY)
	if diff := anchorWX - afterWX; !(diff >= -1e-2) || !(diff <= 1e-2) {
		t.Fatalf("ZoomAt did not preserve cursor world X: %v vs %v", anchorWX, afterWX)
	}
	if diff := anchorWY - afterWY; !(diff >= -1e-2) || !(diff <= 1e-2) {
		t.Fatalf("ZoomAt did not preserve cursor world Y: %v vs %v", anchorWY, afterWY)
	}
	canvas.ZoomAt(100, cursorSX, cursorSY)
	if canvas.Zoom != canvas.MaxZoom {
		t.Fatalf("expected zoom clamped to MaxZoom %v, got %v", canvas.MaxZoom, canvas.Zoom)
	}
	canvas.ZoomAt(0.001, cursorSX, cursorSY)
	if canvas.Zoom != canvas.MinZoom {
		t.Fatalf("expected zoom clamped to MinZoom %v, got %v", canvas.MinZoom, canvas.Zoom)
	}

	// Single-select, toggle multi-select, and box-select.
	canvas.SelectNode("a")
	if !canvas.IsNodeSelected("a") || len(canvas.SelectedNodes) != 1 {
		t.Fatalf("SelectNode failed: %v", canvas.SelectedNodes)
	}
	canvas.ToggleSelectNode("b")
	if len(canvas.SelectedNodes) != 2 || !canvas.IsNodeSelected("b") {
		t.Fatalf("ToggleSelectNode add failed: %v", canvas.SelectedNodes)
	}
	canvas.ToggleSelectNode("a")
	if len(canvas.SelectedNodes) != 1 || canvas.IsNodeSelected("a") {
		t.Fatalf("ToggleSelectNode remove failed: %v", canvas.SelectedNodes)
	}

	// Box-select covering nodes a and b.
	aNode, bNode := model.Node("a"), model.Node("b")
	minX := min(aNode.X, bNode.X) - 5
	minY := min(aNode.Y, bNode.Y) - 5
	maxX := max(aNode.X+aNode.W, bNode.X+bNode.W) + 5
	maxY := max(aNode.Y+aNode.H, bNode.Y+bNode.H) + 5
	canvas.BeginBoxSelect(minX, minY, false)
	canvas.UpdateBoxSelect(maxX, maxY)
	gotBox := canvas.EndBoxSelect(model)
	if len(gotBox) < 2 || !canvas.IsNodeSelected("a") || !canvas.IsNodeSelected("b") {
		t.Fatalf("BoxSelect expected a and b, got %v", gotBox)
	}

	// Multi-node drag: zero-delta early-out returns changed=false.
	if !canvas.BeginNodeDrag(model, "a", 100, 100) {
		t.Fatal("BeginNodeDrag failed")
	}
	canvas.UpdateNodeDrag(100, 100)
	if _, changed := canvas.EndNodeDrag(); changed {
		t.Fatal("expected zero-delta node drag to report changed=false")
	}

	// Multi-node drag with movement moves both selected nodes together.
	if !canvas.BeginNodeDrag(model, "a", 100, 100) {
		t.Fatal("BeginNodeDrag failed")
	}
	canvas.UpdateNodeDrag(140, 125)
	moved, changed := canvas.EndNodeDrag()
	if !changed || len(moved) < 2 {
		t.Fatalf("expected multi-node drag changed=true with >=2 nodes, got changed=%v moved=%v", changed, moved)
	}
	if moved["a"].X != aNode.X+40 || moved["b"].Y != bNode.Y+25 {
		t.Fatalf("unexpected multi-node moved coords: %v (orig a=%v,%v b=%v,%v)", moved, aNode.X, aNode.Y, bNode.X, bNode.Y)
	}

	// CancelNodeDrag restores non-dragging state cleanly.
	canvas.BeginNodeDrag(model, "a", 10, 10)
	canvas.UpdateNodeDrag(90, 90)
	if !canvas.CancelNodeDrag() || canvas.NodeDrag.Active {
		t.Fatal("CancelNodeDrag did not cancel")
	}

	// Interactive port wiring: valid edge, duplicate rejection, cycle rejection, incompatible kind, single-arity, and Escape cancel.
	if err := model.ValidateWire("a", "out", "b", "in"); err == nil {
		t.Fatal("expected duplicate edge a->b to be rejected")
	}
	if err := model.ValidateWire("b", "out", "a", "in"); err == nil {
		t.Fatal("expected cycle b->a to be rejected when AllowCycles=false")
	}
	if err := model.ValidateWire("a", "out", "a", "in"); err == nil {
		t.Fatal("expected self-loop a->a to be rejected when AllowSelfLoops=false")
	}
	if err := model.ValidateWire("a", "out", "c", "alt"); err == nil {
		t.Fatal("expected incompatible port kinds flow->other to be rejected")
	}
	cInX, cInY, ok := model.PortWorldPos("c", "in", editor.GraphPortIn)
	if !ok {
		t.Fatal("missing c.in port")
	}
	if !canvas.BeginWireDrag(model, "b", "out", cInX, cInY) {
		t.Fatal("BeginWireDrag failed")
	}
	canvas.UpdateWireDrag(model, cInX, cInY)
	if !canvas.WireDrag.Valid || canvas.WireDrag.HoverNode != "c" {
		t.Fatalf("expected valid wire hover on c, got %+v", canvas.WireDrag)
	}
	// Cancel wire drag (simulating Escape).
	if !canvas.CancelInteraction() || canvas.WireDrag.Active {
		t.Fatal("CancelInteraction did not cancel active wire drag")
	}
	// Complete wire drag b->c.
	canvas.BeginWireDrag(model, "b", "out", cInX, cInY)
	fromN, fromP, toN, toP, ok, reason := canvas.EndWireDrag(model)
	if !ok || fromN != "b" || fromP != "out" || toN != "c" || toP != "in" {
		t.Fatalf("EndWireDrag failed: ok=%v %s.%s->%s.%s reason=%q", ok, fromN, fromP, toN, toP, reason)
	}
	model.Edges = append(model.Edges, editor.GraphEdge{ID: "e2", FromNode: fromN, FromPort: fromP, ToNode: toN, ToPort: toP})
	// Output port b.out has Multi=false, so a second outgoing edge must be rejected.
	if err := model.ValidateWire("b", "out", "a", "in"); err == nil {
		t.Fatal("expected single-arity output port b.out to reject second edge")
	}

	// Minimap click-pan shifts viewport.
	canvas.FitAll(model, 800, 400)
	mmX, mmY, mmW, mmH, vis := canvas.MinimapRect(800, 400)
	if !vis {
		t.Fatal("expected minimap visible at 800x400")
	}
	panBefore := canvas.PanX
	if !canvas.PanFromMinimapPoint(model, mmX+mmW*0.85, mmY+mmH*0.2, 800, 400) {
		t.Fatal("PanFromMinimapPoint returned false")
	}
	if canvas.PanX == panBefore {
		t.Fatal("expected PanFromMinimapPoint to move viewport pan")
	}

	// Layout persistence round-trip in clean editor metadata (.nsgo/graph-layouts.json).
	ed, dir := newTestProjectEditor(t)
	if err := ed.SaveGraphLayout("anim/hero.animgraph.yaml", pos1); err != nil {
		t.Fatalf("SaveGraphLayout: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".nsgo", "graph-layouts.json")); err != nil {
		t.Fatalf("expected .nsgo/graph-layouts.json to exist: %v", err)
	}
	reloaded := ed.LoadGraphLayout("anim/hero.animgraph.yaml")
	if len(reloaded) != 3 || reloaded["a"] != pos1["a"] || reloaded["b"] != pos1["b"] {
		t.Fatalf("LoadGraphLayout mismatch: got %v want %v", reloaded, pos1)
	}
}

const sampleAnimGraphYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: animgraph
version: 1
name: HeroAnim
model: models/hero.glb
params:
  - name: speed
    type: float
  - name: strafe
    type: float
  - name: attack
    type: trigger
root:
  layers:
    - name: locomotion
      machine:
        entry: idle
        states:
          - name: idle
            clip: Idle
          - name: move
            blend1d:
              param: speed
              samples:
                - at: 0
                  clip: Walk
                - at: 1
                  clip: Run
          - name: strafe2d
            blend2d:
              paramX: strafe
              paramY: speed
              samples:
                - x: 0
                  y: 0
                  clip: Idle
                - x: 1
                  y: 1
                  clip: Run
        transitions:
          - from: idle
            to: move
            when: speed > 0.1
            xfade: 0.2
    - name: upper
      oneShot:
        clip: Attack
        fire: attack
        fadeIn: 0.05
        fadeOut: 0.1
modifiers:
  - name: look
    lookAt:
      bone: Head
`

func TestAnimGraphEditorWorkflowAndRoundTrip(t *testing.T) {
	ed, dir := newTestProjectEditor(t)
	agPath := filepath.Join(dir, "anim", "hero.animgraph.yaml")
	if err := os.MkdirAll(filepath.Dir(agPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agPath, []byte(sampleAnimGraphYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Traversal refusal.
	if err := ed.OpenAnimGraphProjectFile("../outside.animgraph.yaml"); err == nil {
		t.Fatal("expected traversal rejection")
	}

	// Open via OpenProjectFile routing straight into the 3D AnimGraph visual editor.
	if err := ed.OpenProjectFile("anim/hero.animgraph.yaml"); err != nil {
		t.Fatalf("OpenProjectFile(animgraph): %v", err)
	}
	if !ed.AnimGraphOpen() || ed.AnimGraphDirty() {
		t.Fatalf("expected AnimGraph open and clean, open=%v dirty=%v", ed.AnimGraphOpen(), ed.AnimGraphDirty())
	}

	model := ed.AnimGraphGraphModel()
	if model == nil || model.Node("layer:locomotion") == nil || model.Node("state:locomotion:idle") == nil || model.Node("mod:0") == nil {
		t.Fatalf("expected layers, states, and modifiers in AnimGraphGraphModel: %+v", model)
	}
	if model.ErrorCount() != 0 {
		t.Fatalf("expected valid initial animgraph, got diagnostics: %+v", model.Diagnostics)
	}

	// Create state, wire transition, verify undo/redo.
	if err := ed.AddAnimGraphState("locomotion", resource.AnimGraphState{Name: "jump", Clip: "Jump"}); err != nil {
		t.Fatalf("AddAnimGraphState: %v", err)
	}
	if err := ed.AddAnimGraphTransition("locomotion", resource.AnimGraphTransition{From: "move", To: "jump", When: "speed > 2", XFade: 0.1}); err != nil {
		t.Fatalf("AddAnimGraphTransition: %v", err)
	}
	if !ed.AnimGraphDirty() {
		t.Fatal("expected AnimGraphDirty after edits")
	}

	// Edit BlendSpace1D and drag BlendSpace2D sample with coalesced single-step undo + zero-delta early-out.
	if err := ed.AddAnimGraphBlend1DSample("state:locomotion:move", resource.AnimGraphSample{At: 2, Clip: "Sprint"}); err != nil {
		t.Fatalf("AddAnimGraphBlend1DSample: %v", err)
	}
	// Zero-delta drag should NOT push undo step.
	undoBefore := ed.History.UndoLabel()
	if err := ed.BeginAnimGraphBlendDrag("state:locomotion:strafe2d", 1); err != nil {
		t.Fatalf("BeginAnimGraphBlendDrag: %v", err)
	}
	if err := ed.EndAnimGraphBlendDrag(); err != nil {
		t.Fatalf("EndAnimGraphBlendDrag zero-delta: %v", err)
	}
	if ed.History.UndoLabel() != undoBefore {
		t.Fatalf("zero-delta blend drag should not record undo step: %q vs %q", ed.History.UndoLabel(), undoBefore)
	}
	// Real drag coalesces multiple updates into a single undo step.
	if err := ed.BeginAnimGraphBlendDrag("state:locomotion:strafe2d", 1); err != nil {
		t.Fatal(err)
	}
	_ = ed.UpdateAnimGraphBlendDrag(0.5, 0.5)
	_ = ed.UpdateAnimGraphBlendDrag(0.75, 0.8)
	if err := ed.EndAnimGraphBlendDrag(); err != nil {
		t.Fatal(err)
	}
	if s := ed.AnimGraph().Root.Layers[0].Machine.States[2].Blend2D.Samples[1]; s.X != 0.75 || s.Y != 0.8 {
		t.Fatalf("expected moved blend2d sample (0.75, 0.8), got (%v, %v)", s.X, s.Y)
	}
	ed.Undo()
	if s := ed.AnimGraph().Root.Layers[0].Machine.States[2].Blend2D.Samples[1]; s.X != 1 || s.Y != 1 {
		t.Fatalf("expected Undo to restore blend2d sample in 1 step, got (%v, %v)", s.X, s.Y)
	}
	ed.Redo()

	// Validation error badges on offending nodes (dangling transition target + bad condition).
	if err := ed.AddAnimGraphTransition("locomotion", resource.AnimGraphTransition{From: "idle", To: "missing_state", When: "unknown_var > 1"}); err != nil {
		t.Fatal(err)
	}
	diags := ed.AnimGraphDiagnostics()
	hasDangling := false
	for _, dg := range diags {
		if dg.Severity == editor.GraphDiagError && dg.NodeID == "state:locomotion:idle" && strings.Contains(dg.Message, "missing_state") {
			hasDangling = true
		}
	}
	if !hasDangling {
		t.Fatalf("expected dangling transition diagnostic on state:locomotion:idle, got %+v", diags)
	}
	// Undo removes the broken transition cleanly.
	ed.Undo()
	if len(ed.AnimGraphDiagnostics()) != 0 {
		t.Fatalf("expected diagnostics clear after undoing broken transition, got %+v", ed.AnimGraphDiagnostics())
	}

	// A negative exitTime is flagged on the transition's source state like a negative xfade.
	if err := ed.AddAnimGraphTransition("locomotion", resource.AnimGraphTransition{From: "idle", To: "idle", ExitTime: -0.5}); err != nil {
		t.Fatal(err)
	}
	hasExitTime := false
	for _, dg := range ed.AnimGraphDiagnostics() {
		if dg.Severity == editor.GraphDiagError && dg.NodeID == "state:locomotion:idle" && dg.Field == "transition.exitTime" {
			hasExitTime = true
		}
	}
	if !hasExitTime {
		t.Fatalf("expected negative exitTime diagnostic on state:locomotion:idle, got %+v", ed.AnimGraphDiagnostics())
	}
	ed.Undo()

	// Commit layout positions (persisted in sidecar, NOT in *.animgraph.yaml) and save.
	ed.CommitAnimGraphNodePositions(map[string]editor.GraphPos{
		"state:locomotion:idle": {X: 120, Y: 80},
		"state:locomotion:move": {X: 380, Y: 80},
	})
	if err := ed.SaveAnimGraph(); err != nil {
		t.Fatalf("SaveAnimGraph: %v", err)
	}
	if ed.AnimGraphDirty() {
		t.Fatal("expected AnimGraph clean after save")
	}

	// Re-parse saved YAML cleanly with pkg/resource AND pkg/anim3d.ParseGraph!
	savedBytes, err := os.ReadFile(agPath)
	if err != nil {
		t.Fatal(err)
	}
	parsedRes, err := resource.ParseAs[*resource.AnimGraph](savedBytes)
	if err != nil {
		t.Fatalf("resource.ParseAs(AnimGraph) failed on saved bytes: %v", err)
	}
	if len(parsedRes.Root.Layers[0].Machine.States) != 4 {
		t.Fatalf("expected 4 states after round-trip, got %d", len(parsedRes.Root.Layers[0].Machine.States))
	}
	gltfDoc := makeMinimalGLTFDocWithClips("Idle", "Walk", "Run", "Sprint", "Jump", "Attack")
	if _, err := anim3d.ParseGraph(savedBytes, gltfDoc); err != nil {
		t.Fatalf("anim3d.ParseGraph failed on saved *.animgraph.yaml: %v", err)
	}

	// Mount AnimGraphPanelView via nsgotest to ensure clean rendering.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rev := core.NewSignal(cx, uint64(0))
		return editor.AnimGraphPanelView(cx, ed, rev)
	}, nsgotest.Size(1120, 500))
	if !app.Exists("id:animgraph-panel") || !app.Exists("id:animgraph-canvas") {
		t.Fatal("expected animgraph-panel and animgraph-canvas to render")
	}
}

const sampleBTYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/bt.v1.json
version: 1
name: GuardPatrol
blackboard:
  - key: has_target
    type: bool
    default: false
  - key: alert_level
    type: int
    default: 0
root:
  type: selector
  name: RootSelector
  children:
    - type: blackboard_condition
      name: HasTarget
      key: has_target
      op: eq
      value: true
      abort: lower
      child:
        type: sequence
        name: Engage
        children:
          - type: cooldown
            duration: 1s
            child:
              type: action
              action: attack
    - type: wait
      name: IdleWait
      duration: 500ms
`

func TestBehaviorTreeEditorWorkflowAndRoundTrip(t *testing.T) {
	ed, dir := newTestProjectEditor(t)
	btPath := filepath.Join(dir, "ai", "guard.bt.yaml")
	if err := os.MkdirAll(filepath.Dir(btPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(btPath, []byte(sampleBTYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Verify all 21 BT node types are classified.
	if len(editor.AllBTNodeTypes) != 21 {
		t.Fatalf("expected 21 BT node types, got %d", len(editor.AllBTNodeTypes))
	}

	// Traversal refusal.
	if err := ed.OpenBehaviorTreeProjectFile("../evil.bt.yaml"); err == nil {
		t.Fatal("expected traversal rejection")
	}

	// Route via OpenProjectFile.
	if err := ed.OpenProjectFile("ai/guard.bt.yaml"); err != nil {
		t.Fatalf("OpenProjectFile(bt): %v", err)
	}
	if !ed.BehaviorTreeOpen() || ed.BehaviorTreeDirty() {
		t.Fatalf("expected BT open and clean, open=%v dirty=%v", ed.BehaviorTreeOpen(), ed.BehaviorTreeDirty())
	}

	model := ed.BehaviorTreeGraphModel()
	if model == nil || model.LayoutDir != editor.GraphLayoutTopDown || model.AllowCycles {
		t.Fatalf("unexpected BT graph model config: %+v", model)
	}
	if model.ErrorCount() != 0 {
		t.Fatalf("expected clean initial BT diagnostics, got %+v", model.Diagnostics)
	}

	// Create composite, decorator, and leaf nodes.
	patrolID, err := ed.AddBTChildNode("root", ai.BTNodeDoc{Type: ai.BTNodeSequence, Name: "Patrol"})
	if err != nil {
		t.Fatalf("AddBTChildNode(sequence): %v", err)
	}
	// Empty composite triggers live validation error badge!
	if diags := ed.BehaviorTreeDiagnostics(); len(diags) == 0 || diags[0].NodeID != patrolID {
		t.Fatalf("expected empty composite diagnostic on %s, got %+v", patrolID, diags)
	}

	invID, err := ed.AddBTChildNode(patrolID, ai.BTNodeDoc{Type: ai.BTNodeInverter, Name: "NotBlocked"})
	if err != nil {
		t.Fatalf("AddBTChildNode(inverter): %v", err)
	}
	// Decorator missing child triggers error badge on invID.
	hasMissingChild := false
	for _, dg := range ed.BehaviorTreeDiagnostics() {
		if dg.NodeID == invID && dg.Severity == editor.GraphDiagError {
			hasMissingChild = true
		}
	}
	if !hasMissingChild {
		t.Fatalf("expected decorator-missing-child diagnostic on %s", invID)
	}

	// Spawn a detached leaf and wire decorator -> leaf via WireBTNode.
	detID, err := ed.AddBTDetachedNode(ai.BTNodeDoc{Type: ai.BTNodeCondition, Condition: "is_blocked"})
	if err != nil {
		t.Fatalf("AddBTDetachedNode: %v", err)
	}
	if err := ed.WireBTNode(invID, detID); err != nil {
		t.Fatalf("WireBTNode(decorator -> detached leaf): %v", err)
	}

	// Decorator single-child arity guard: wiring a second child to occupied decorator must fail.
	extraLeaf, err := ed.AddBTDetachedNode(ai.BTNodeDoc{Type: ai.BTNodeAction, Action: "walk"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.WireBTNode(invID, extraLeaf); err == nil {
		t.Fatal("expected single-child decorator arity error")
	}
	// Wire extraLeaf onto patrol composite instead.
	if err := ed.WireBTNode(patrolID, extraLeaf); err != nil {
		t.Fatalf("WireBTNode(composite -> leaf): %v", err)
	}

	// Cycle guard: wiring descendant patrolID -> ancestor root must fail.
	if err := ed.WireBTNode(patrolID, "root"); err == nil {
		t.Fatal("expected cycle/root reparent rejection")
	}
	if err := ed.WireBTNode(invID, patrolID); err == nil {
		t.Fatal("expected cycle rejection when wiring descendant to ancestor")
	}

	// Reorder children under patrolID.
	if err := ed.ReorderBTChild(patrolID, 0, 1); err != nil {
		t.Fatalf("ReorderBTChild: %v", err)
	}

	// Typed Blackboard editing + unknown key warning diagnostic.
	var patrolSpeed any = 3.5
	if err := ed.AddBTBlackboardKey(ai.BTBlackboardKeyDoc{Key: "patrol_speed", Type: ai.BBTypeFloat, Default: &patrolSpeed}); err != nil {
		t.Fatalf("AddBTBlackboardKey: %v", err)
	}
	if err := ed.UpdateBTNode("root/0", func(n *ai.BTNodeDoc) { n.Key = "undeclared_key" }); err != nil {
		t.Fatal(err)
	}
	hasUnknownKeyWarn := false
	for _, dg := range ed.BehaviorTreeDiagnostics() {
		if dg.NodeID == "root/0" && dg.Severity == editor.GraphDiagWarning && strings.Contains(dg.Message, "undeclared_key") {
			hasUnknownKeyWarn = true
		}
	}
	if !hasUnknownKeyWarn {
		t.Fatalf("expected unknown blackboard key warning on root/0, got %+v", ed.BehaviorTreeDiagnostics())
	}
	ed.Undo() // restores has_target

	// Delete decorator with relinkChildren=true promotes its child cleanly.
	if err := ed.RemoveBTNode(patrolID+"/1", true); err != nil {
		t.Fatalf("RemoveBTNode(relink): %v", err)
	}
	ed.Undo()
	ed.Redo()

	// Save and re-parse cleanly with pkg/ai.ParseBehaviorTree!
	if err := ed.SaveBehaviorTree(); err != nil {
		t.Fatalf("SaveBehaviorTree: %v", err)
	}
	if ed.BehaviorTreeDirty() {
		t.Fatal("expected BehaviorTree clean after save")
	}
	savedBytes, err := os.ReadFile(btPath)
	if err != nil {
		t.Fatal(err)
	}
	parsedBT, err := ai.ParseBehaviorTree(savedBytes)
	if err != nil {
		t.Fatalf("ai.ParseBehaviorTree failed on saved *.bt.yaml: %v", err)
	}
	if len(parsedBT.Blackboard) != 3 {
		t.Fatalf("expected 3 blackboard keys after round-trip, got %d", len(parsedBT.Blackboard))
	}

	// UI render smoke test.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rev := core.NewSignal(cx, uint64(0))
		return editor.BehaviorTreePanelView(cx, ed, rev)
	}, nsgotest.Size(1120, 500))
	if !app.Exists("id:bt-panel") || !app.Exists("id:bt-canvas") {
		t.Fatal("expected bt-panel and bt-canvas to render")
	}
}

const sampleYarnText = `title: Start
tags: intro
---
Guide: Welcome traveler!
-> Ask about the village
    <<jump Village>>
-> Leave quietly
    <<jump Farewell>>
===

title: Village
---
Guide: The village lies to the north.
<<jump Farewell>>
===

title: Farewell
---
Guide: Safe journeys.
<<stop>>
===
`

func TestYarnDialogueEditorWorkflowAndRoundTrip(t *testing.T) {
	ed, dir := newTestProjectEditor(t)
	yarnPath := filepath.Join(dir, "story", "guide.yarn")
	if err := os.MkdirAll(filepath.Dir(yarnPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yarnPath, []byte(sampleYarnText), 0o644); err != nil {
		t.Fatal(err)
	}

	// Traversal refusal.
	if err := ed.OpenYarnProjectFile("../secret.yarn"); err == nil {
		t.Fatal("expected traversal rejection")
	}

	// Route via OpenProjectFile.
	if err := ed.OpenProjectFile("story/guide.yarn"); err != nil {
		t.Fatalf("OpenProjectFile(yarn): %v", err)
	}
	if !ed.YarnOpen() || ed.YarnDirty() {
		t.Fatalf("expected Yarn open and clean, open=%v dirty=%v", ed.YarnOpen(), ed.YarnDirty())
	}

	// Add an unreachable & dead-end passage; verify BFS highlighting and diagnostics.
	if err := ed.AddYarnPassage("SecretRoom", "bonus", "Narrator: A hidden chamber."); err != nil {
		t.Fatalf("AddYarnPassage: %v", err)
	}
	model := ed.YarnGraphModel()
	secretNode := model.Node("SecretRoom")
	if secretNode == nil || !secretNode.Dimmed {
		t.Fatalf("expected SecretRoom to be marked Dimmed (unreachable), got %+v", secretNode)
	}
	hasUnreachable, hasDeadEnd := false, false
	for _, dg := range ed.YarnDiagnostics() {
		if dg.NodeID == "SecretRoom" && strings.Contains(dg.Message, "unreachable") {
			hasUnreachable = true
		}
		if dg.NodeID == "SecretRoom" && strings.Contains(dg.Message, "dead end") {
			hasDeadEnd = true
		}
	}
	if !hasUnreachable || !hasDeadEnd {
		t.Fatalf("expected unreachable + dead-end warnings on SecretRoom, got %+v", ed.YarnDiagnostics())
	}

	// Wire choice edge Village -> SecretRoom, and SecretRoom -> Farewell; SecretRoom becomes reachable and not a dead end!
	if err := ed.AddYarnJumpEdge("Village", "SecretRoom", "Explore the secret room"); err != nil {
		t.Fatalf("AddYarnJumpEdge: %v", err)
	}
	if err := ed.AddYarnJumpEdge("SecretRoom", "Farewell", ""); err != nil {
		t.Fatalf("AddYarnJumpEdge: %v", err)
	}
	if !ed.YarnReachablePassages()["SecretRoom"] {
		t.Fatal("expected SecretRoom to become reachable after wiring")
	}

	// Rename SecretRoom -> Vault and verify incoming <<jump SecretRoom>> in Village is updated cleanly!
	if err := ed.RenameYarnPassage("SecretRoom", "Vault"); err != nil {
		t.Fatalf("RenameYarnPassage: %v", err)
	}
	doc := ed.YarnDoc()
	foundUpdatedJump := false
	for _, p := range doc.Passages {
		if p.Title == "Village" && strings.Contains(p.Body, "<<jump Vault>>") {
			foundUpdatedJump = true
		}
	}
	if !foundUpdatedJump {
		t.Fatalf("expected RenameYarnPassage to rewrite incoming <<jump>> in Village: %+v", doc.Passages)
	}

	// Introduce a broken jump and verify error badge & save refusal.
	if err := ed.AddYarnJumpEdge("Vault", "DoesNotExist", ""); err != nil {
		t.Fatal(err)
	}
	hasBroken := false
	for _, dg := range ed.YarnDiagnostics() {
		if dg.NodeID == "Vault" && dg.Severity == editor.GraphDiagError && strings.Contains(dg.Message, "DoesNotExist") {
			hasBroken = true
		}
	}
	if !hasBroken {
		t.Fatalf("expected broken jump error badge on Vault, got %+v", ed.YarnDiagnostics())
	}
	if _, err := ed.SaveYarnText(); err == nil {
		t.Fatal("expected SaveYarnText to refuse broken <<jump>> target")
	}

	// Undo removes the broken jump; save and re-parse cleanly with pkg/dialogue.ParseYarn!
	ed.Undo()
	if err := ed.SaveYarn(); err != nil {
		t.Fatalf("SaveYarn: %v", err)
	}
	if ed.YarnDirty() {
		t.Fatal("expected Yarn clean after save")
	}
	savedBytes, err := os.ReadFile(yarnPath)
	if err != nil {
		t.Fatal(err)
	}
	script, err := dialogue.ParseYarn(string(savedBytes))
	if err != nil {
		t.Fatalf("dialogue.ParseYarn failed on saved *.yarn: %v", err)
	}
	if !script.HasNode("Start") || !script.HasNode("Vault") || script.HasNode("SecretRoom") {
		t.Fatalf("unexpected parsed yarn nodes: %v", script.Nodes())
	}

	// UI render smoke test.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rev := core.NewSignal(cx, uint64(0))
		return editor.YarnPanelView(cx, ed, rev)
	}, nsgotest.Size(1120, 500))
	if !app.Exists("id:yarn-panel") || !app.Exists("id:yarn-canvas") {
		t.Fatal("expected yarn-panel and yarn-canvas to render")
	}
}

func TestNodeGraphDragCancellationOnLifecycle(t *testing.T) {
	ed, _ := newTestProjectEditor(t)
	if err := ed.OpenAnimGraphYAML([]byte(sampleAnimGraphYAML)); err != nil {
		t.Fatal(err)
	}
	model := ed.AnimGraphGraphModel()
	c := ed.AnimGraphCanvas()

	// Active node drag must cancel before Undo/Redo.
	if !c.BeginNodeDrag(model, "state:locomotion:idle", 10, 10) {
		t.Fatal("BeginNodeDrag failed")
	}
	c.UpdateNodeDrag(50, 50)
	if !c.Dragging() {
		t.Fatal("expected Dragging=true")
	}
	ed.Undo()
	if c.Dragging() {
		t.Fatal("expected Undo to cancel active node graph drag")
	}
	ed.Redo()

	// Active wire drag must cancel before Save / OpenDemo.
	model = ed.AnimGraphGraphModel()
	if !c.BeginWireDrag(model, "state:locomotion:idle", "out", 50, 50) {
		t.Fatal("BeginWireDrag failed")
	}
	if !c.WireDrag.Active {
		t.Fatal("expected WireDrag.Active=true")
	}
	if err := ed.OpenDemo(); err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	if ed.AnimGraphOpen() {
		t.Fatal("expected OpenDemo to reset open AnimGraph editor")
	}
}

func TestAnimGraphBlendPlotDragStabilityAndFiniteGuards(t *testing.T) {
	ed, dir := newTestProjectEditor(t)
	agPath := filepath.Join(dir, "anim", "hero.animgraph.yaml")
	if err := os.MkdirAll(filepath.Dir(agPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agPath, []byte(sampleAnimGraphYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenAnimGraphProjectFile("anim/hero.animgraph.yaml"); err != nil {
		t.Fatal(err)
	}

	// Non-finite blend sample coordinates must be rejected.
	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))
	if err := ed.AddAnimGraphBlend1DSample("state:locomotion:move", resource.AnimGraphSample{At: nan32, Clip: "Bad"}); err == nil {
		t.Fatal("expected NaN blend1d At to be rejected")
	}
	if err := ed.SetAnimGraphBlend1DSample("state:locomotion:move", 0, resource.AnimGraphSample{At: inf32, Clip: "Bad"}); err == nil {
		t.Fatal("expected Inf blend1d At to be rejected")
	}
	if err := ed.AddAnimGraphBlend2DSample("state:locomotion:strafe2d", resource.AnimGraphSample2D{X: nan32, Y: 0, Clip: "Bad"}); err == nil {
		t.Fatal("expected NaN blend2d X to be rejected")
	}
	if err := ed.SetAnimGraphBlend2DSample("state:locomotion:strafe2d", 0, resource.AnimGraphSample2D{X: 0, Y: inf32, Clip: "Bad"}); err == nil {
		t.Fatal("expected Inf blend2d Y to be rejected")
	}

	// Unsupported pose->pose and cross-layer wires must be rejected at live ValidateWire time.
	model := ed.AnimGraphGraphModel()
	if err := model.ValidateWire("layer:locomotion", "pose", "mod:0", "pose"); err == nil {
		t.Fatal("expected pose->pose wire to be rejected by ValidateWire")
	}
	if err := model.ValidateWire("state:locomotion:idle", "out", "state:locomotion:move", "in"); err != nil {
		t.Fatalf("expected valid same-layer state transition wire, got %v", err)
	}

	// RenameAnimGraphState migrates persisted node position key.
	ed.CommitAnimGraphNodePositions(map[string]editor.GraphPos{
		"state:locomotion:move": {X: 250, Y: 140},
	})
	if err := ed.RenameAnimGraphState("locomotion", "move", "run_blend"); err != nil {
		t.Fatalf("RenameAnimGraphState: %v", err)
	}
	renamedNode := ed.AnimGraphGraphModel().Node("state:locomotion:run_blend")
	if renamedNode == nil || renamedNode.X != 250 || renamedNode.Y != 140 {
		t.Fatalf("expected migrated node position (250,140), got %+v", renamedNode)
	}

	// SaveAnimGraphYAML rejects invalid transition When condition; AnimGraphDiagnostics runs catch-all Validate().
	if err := ed.AddAnimGraphTransition("locomotion", resource.AnimGraphTransition{From: "idle", To: "run_blend", When: "bogus_param > 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SaveAnimGraphYAML(); err == nil {
		t.Fatal("expected SaveAnimGraphYAML to reject invalid transition condition")
	}
	ed.Undo()

	// Catch-all ag.Validate() catches negative fadeIn in diagnostics.
	if err := ed.UpdateAnimGraphLayer("upper", func(l *resource.AnimGraphLayer) {
		l.OneShot.FadeIn = -1
	}); err != nil {
		t.Fatal(err)
	}
	if diags := ed.AnimGraphDiagnostics(); len(diags) == 0 {
		t.Fatal("expected catch-all ag.Validate() diagnostic for negative fadeIn")
	}
	ed.Undo()

	// Blend drag cancel restores pre-drag state without recording history.
	if err := ed.BeginAnimGraphBlendDrag("state:locomotion:strafe2d", 1); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateAnimGraphBlendDrag(4.5, 4.5); err != nil {
		t.Fatal(err)
	}
	if !ed.CancelAnimGraphBlendDrag() {
		t.Fatal("expected CancelAnimGraphBlendDrag to return true")
	}
	if s := ed.AnimGraph().Root.Layers[0].Machine.States[2].Blend2D.Samples[1]; s.X != 1 || s.Y != 1 {
		t.Fatalf("expected CancelAnimGraphBlendDrag to restore (1,1), got (%v,%v)", s.X, s.Y)
	}

	// Unsaved indicator: dirty AnimGraph marks Editor.HasUnsavedChanges and window title "*".
	if err := ed.AddAnimGraphState("locomotion", resource.AnimGraphState{Name: "dash", Clip: "Run"}); err != nil {
		t.Fatal(err)
	}
	if !ed.HasUnsavedChanges() || !strings.Contains(ed.WindowTitle(), "*") {
		t.Fatalf("expected unsaved state and '*' window title, dirty=%v title=%q", ed.HasUnsavedChanges(), ed.WindowTitle())
	}
}

func TestBehaviorTreeDetachedSubtreesMultiDeleteAndRelinkGuards(t *testing.T) {
	ed, dir := newTestProjectEditor(t)
	btPath := filepath.Join(dir, "ai", "guard.bt.yaml")
	if err := os.MkdirAll(filepath.Dir(btPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(btPath, []byte(sampleBTYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenBehaviorTreeProjectFile("ai/guard.bt.yaml"); err != nil {
		t.Fatal(err)
	}

	// Detached subtree editing: create composite in detached workspace, add/edit/reorder/wire/delete children inside detached:0/...!
	detComp, err := ed.AddBTDetachedNode(ai.BTNodeDoc{Type: ai.BTNodeSequence, Name: "DetSeq"})
	if err != nil {
		t.Fatalf("AddBTDetachedNode: %v", err)
	}
	detC0, err := ed.AddBTChildNode(detComp, ai.BTNodeDoc{Type: ai.BTNodeAction, Action: "step_a"})
	if err != nil {
		t.Fatalf("AddBTChildNode under detached composite: %v", err)
	}
	detC1, err := ed.AddBTChildNode(detComp, ai.BTNodeDoc{Type: ai.BTNodeAction, Action: "step_b"})
	if err != nil {
		t.Fatalf("AddBTChildNode 2 under detached composite: %v", err)
	}
	if err := ed.UpdateBTNode(detC0, func(n *ai.BTNodeDoc) { n.Name = "StepA" }); err != nil {
		t.Fatalf("UpdateBTNode inside detached subtree: %v", err)
	}
	if err := ed.ReorderBTChild(detComp, 0, 1); err != nil {
		t.Fatalf("ReorderBTChild inside detached subtree: %v", err)
	}
	// Wire a child from detached:0/1 onto root directly.
	if err := ed.WireBTNode("root", detC1); err != nil {
		t.Fatalf("WireBTNode from detached subtree child to root: %v", err)
	}
	// Delete remaining child inside detached:0 and then delete detached:0 itself.
	if err := ed.RemoveBTNode(detComp+"/0", false); err != nil {
		t.Fatalf("RemoveBTNode inside detached subtree: %v", err)
	}
	if err := ed.RemoveBTNode(detComp, false); err != nil {
		t.Fatalf("RemoveBTNode detached root: %v", err)
	}

	// Relinking a multi-child composite under a single-child decorator preserves ALL children (first promoted, extras detached).
	decID, err := ed.AddBTChildNode("root", ai.BTNodeDoc{Type: ai.BTNodeInverter, Name: "Wrap"})
	if err != nil {
		t.Fatal(err)
	}
	compID, err := ed.AddBTChildNode(decID, ai.BTNodeDoc{Type: ai.BTNodeSequence, Name: "Multi"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ed.AddBTChildNode(compID, ai.BTNodeDoc{Type: ai.BTNodeAction, Action: "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.AddBTChildNode(compID, ai.BTNodeDoc{Type: ai.BTNodeAction, Action: "second"}); err != nil {
		t.Fatal(err)
	}
	if err := ed.RemoveBTNode(compID, true); err != nil {
		t.Fatalf("RemoveBTNode(relink multi-child under decorator): %v", err)
	}
	// First child promoted to decorator's child; second child preserved as detached:0!
	m := ed.BehaviorTreeGraphModel()
	if m.Node(decID+"/c") == nil || m.Node("detached:0") == nil {
		t.Fatalf("expected promoted child at %s/c and preserved extra at detached:0", decID)
	}
	// Detached nodes keep BT dirty and block silent-drop saves until wired or deleted.
	if !ed.BehaviorTreeDirty() {
		t.Fatal("expected BehaviorTreeDirty when detached nodes exist")
	}
	if _, err := ed.SaveBehaviorTreeYAML(); err == nil {
		t.Fatal("expected SaveBehaviorTreeYAML to refuse silently dropping detached nodes")
	}
	if err := ed.RemoveBTNode("detached:0", false); err != nil {
		t.Fatal(err)
	}

	// DetachBTNode detaches without destroying, and Undo restores it.
	if err := ed.DetachBTNode(decID); err != nil {
		t.Fatalf("DetachBTNode: %v", err)
	}
	if ed.BehaviorTreeGraphModel().Node("detached:0") == nil {
		t.Fatal("expected DetachBTNode to move subtree into detached:0")
	}
	ed.Undo()

	// Non-finite weight guard on weighted_selector.
	wsID, err := ed.AddBTChildNode("root", ai.BTNodeDoc{Type: ai.BTNodeWeightedSelector, Name: "WS"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ed.AddBTChildNode(wsID, ai.BTNodeDoc{Type: ai.BTNodeAction, Action: "a", Weight: math.NaN()}); err != nil {
		t.Fatal(err)
	}
	// Relative subtree self-cycle and invalid Wait duration diagnostics.
	subID, err := ed.AddBTChildNode("root", ai.BTNodeDoc{Type: ai.BTNodeSubtree, Path: "./guard.bt.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	waitID, err := ed.AddBTChildNode("root", ai.BTNodeDoc{Type: ai.BTNodeWait, Duration: "not-a-duration"})
	if err != nil {
		t.Fatal(err)
	}
	hasSelfCycle, hasBadWait := false, false
	for _, dg := range ed.BehaviorTreeDiagnostics() {
		if dg.NodeID == subID && strings.Contains(dg.Message, "self-cycle") {
			hasSelfCycle = true
		}
		if dg.NodeID == waitID && strings.Contains(dg.Message, "invalid wait duration") {
			hasBadWait = true
		}
	}
	if !hasSelfCycle || !hasBadWait {
		t.Fatalf("expected relative self-cycle and invalid wait diagnostics, got %+v", ed.BehaviorTreeDiagnostics())
	}

	// Typed slice cloning in blackboard defaults does not alias caller slice.
	vec := []float64{1, 2}
	var def any = vec
	if err := ed.AddBTBlackboardKey(ai.BTBlackboardKeyDoc{Key: "spawn_pos", Type: ai.BBTypeVec2, Default: &def}); err != nil {
		t.Fatal(err)
	}
	vec[0] = 999
	bb := ed.BehaviorTree().Blackboard
	gotVec := (*bb[len(bb)-1].Default).([]float64)
	if gotVec[0] != 1 {
		t.Fatalf("expected cloned typed slice independent of caller mutation, got %v", gotVec)
	}
}

func TestYarnHeaderCommentsTitleValidationChoiceDeleteAndDraftInput(t *testing.T) {
	ed, _ := newTestProjectEditor(t)
	src := `title: Start // entry passage comment
url: https://nsgo.games/docs // keep url scheme
---
Guide: Hello!
-> Choice with trailing comment
    <<jump End>>
    // comment before next line
    Guide: Still inside choice!
===

title: End
---
Guide: Bye!
<<stop>>
===
`
	if err := ed.OpenYarnText(src); err != nil {
		t.Fatalf("OpenYarnText with header inline comments: %v", err)
	}
	doc := ed.YarnDoc()
	if doc.Passages[0].Title != "Start" {
		t.Fatalf("expected inline comment stripped from title, got %q", doc.Passages[0].Title)
	}
	if len(doc.Passages[0].Headers) != 1 || doc.Passages[0].Headers[0].Value != "https://nsgo.games/docs" {
		t.Fatalf("expected https:// preserved while stripping comment, got %+v", doc.Passages[0].Headers)
	}

	// Reserved syntax in passage titles and jump targets must be rejected.
	for _, bad := range []string{"foo//bar", "a<<b", "a>>b", "---", "==="} {
		if err := ed.AddYarnPassage(bad, "", "hi"); err == nil {
			t.Fatalf("expected AddYarnPassage(%q) to fail", bad)
		}
		if err := ed.RenameYarnPassage("End", bad); err == nil {
			t.Fatalf("expected RenameYarnPassage(%q) to fail", bad)
		}
		if err := ed.AddYarnJumpEdge("Start", bad, ""); err == nil {
			t.Fatalf("expected AddYarnJumpEdge(%q) to fail", bad)
		}
	}

	// RemoveYarnJumpEdge preserves the enclosing '-> choice' line when further indented lines follow after a comment/blank line.
	if err := ed.RemoveYarnJumpEdge("Start", 0); err != nil {
		t.Fatalf("RemoveYarnJumpEdge: %v", err)
	}
	if !strings.Contains(ed.YarnDoc().Passages[0].Body, "-> Choice with trailing comment") {
		t.Fatalf("expected enclosing choice header preserved when choice body continues after comment: %q", ed.YarnDoc().Passages[0].Body)
	}
	ed.Undo()

	// UpdateYarnPassage preserves trailing newline while editing; SaveYarnText normalizes cleanly.
	if err := ed.UpdateYarnPassage("End", "", "Guide: Bye!\n<<stop>>\n"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(ed.YarnDoc().Passages[1].Body, "\n") {
		t.Fatalf("expected trailing newline preserved in UpdateYarnPassage, got %q", ed.YarnDoc().Passages[1].Body)
	}
	if saved, err := ed.SaveYarnText(); err != nil {
		t.Fatalf("SaveYarnText: %v", err)
	} else if _, err := dialogue.ParseYarn(saved); err != nil {
		t.Fatalf("dialogue.ParseYarn on saved text: %v", err)
	}

	// Syntax error alongside a broken jump must still surface in YarnDiagnostics().
	if err := ed.UpdateYarnPassage("End", "", "<<jump Missing>>\n<<endif>>"); err != nil {
		t.Fatal(err)
	}
	diags := ed.YarnDiagnostics()
	hasBroken, hasSyntax := false, false
	for _, dg := range diags {
		if strings.Contains(dg.Message, "Missing") {
			hasBroken = true
		}
		if strings.Contains(dg.Message, "endif") {
			hasSyntax = true
		}
	}
	if !hasBroken || !hasSyntax {
		t.Fatalf("expected both broken-jump and syntax diagnostics, got %+v", diags)
	}
	ed.Undo()

	// UI test: Yarn multiline input uses specInputField (setting Editor.IsTyping while focused) and commits on blur.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 760), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: true, Locale: "en-US"}))
	app.Settle()
	if !app.Exists("id:yarn-body-input") {
		t.Fatal("expected yarn-body-input to render")
	}
	app.Focus("id:yarn-body-input")
	app.Settle()
	if !ed.IsTyping() {
		t.Fatal("expected Editor.IsTyping() == true while yarn-body-input is focused")
	}
	app.Type("id:yarn-body-input", "Edited line\n")
	app.Settle()
	app.Focus("id:yarn-canvas-wrap")
	app.Settle()
	if ed.IsTyping() {
		t.Fatal("expected Editor.IsTyping() == false after blurring yarn-body-input")
	}
	if !strings.Contains(ed.YarnDoc().Passages[len(ed.YarnDoc().Passages)-1].Body, "Edited line") &&
		!strings.Contains(ed.YarnDoc().Passages[0].Body, "Edited line") {
		t.Fatalf("expected blur to commit yarn-body-input draft into YarnDoc, got passages=%+v", ed.YarnDoc().Passages)
	}
}

func TestNodeGraphCanvasGuardsSymlinksDisconnectedCyclesAndUnsavedMemo(t *testing.T) {
	// Nil canvas safety.
	var nilCanvas *editor.NodeGraphCanvas
	if x, y := nilCanvas.WorldToScreen(10, 20); x != 10 || y != 20 {
		t.Fatalf("nil WorldToScreen = (%v,%v)", x, y)
	}
	if x, y := nilCanvas.ScreenToWorld(10, 20); x != 10 || y != 20 {
		t.Fatalf("nil ScreenToWorld = (%v,%v)", x, y)
	}

	// Non-finite guards + MinZoom > MaxZoom + PruneSelection(nil) + EndWireDrag(nil).
	c := editor.NewNodeGraphCanvas()
	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))
	c.MinZoom = 3
	c.MaxZoom = 1
	c.Zoom = nan32
	c.PanX = inf32
	c.PanY = nan32
	c.ZoomAt(1.5, nan32, 10)
	c.ZoomAt(nan32, 10, 10)
	if _, _, _, _, vis := c.MinimapRect(nan32, 400); vis {
		t.Fatal("expected MinimapRect(NaN, 400) to return visible=false")
	}
	c.SelectNode("a")
	c.PruneSelection(nil)
	if len(c.SelectedNodes) != 0 || c.SelectedEdge != "" {
		t.Fatal("expected PruneSelection(nil) to clear selection")
	}

	// Disconnected cycle spreads across distinct ranks in AutoLayoutGraph.
	cycModel := &editor.NodeGraphModel{
		LayoutDir: editor.GraphLayoutLeftToRight,
		Nodes: []editor.GraphNode{
			{ID: "root", Entry: true, W: 160, H: 70},
			{ID: "c1", W: 160, H: 70},
			{ID: "c2", W: 160, H: 70},
		},
		Edges: []editor.GraphEdge{
			{ID: "e1", FromNode: "c1", ToNode: "c2"},
			{ID: "e2", FromNode: "c2", ToNode: "c1"},
		},
	}
	pos := editor.AutoLayoutGraph(cycModel)
	if pos["c1"].X == pos["c2"].X {
		t.Fatalf("expected disconnected cycle nodes c1 and c2 in distinct columns, got c1=%v c2=%v", pos["c1"], pos["c2"])
	}

	// BeginMinimapDrag snapshots bounds cleanly.
	editor.ApplyGraphPositions(cycModel, pos)
	c.FitAll(cycModel, 800, 400)
	mmX, mmY, mmW, mmH, vis := c.MinimapRect(800, 400)
	if !vis || !c.BeginMinimapDrag(cycModel, mmX+mmW*0.8, mmY+mmH*0.5, 800, 400) {
		t.Fatal("BeginMinimapDrag failed")
	}
	c.PanFromMinimapPoint(cycModel, mmX+mmW*0.2, mmY+mmH*0.5, 800, 400)
	c.EndMinimapDrag()
	if c.MinimapDrag {
		t.Fatal("expected MinimapDrag=false after EndMinimapDrag")
	}

	// Symlink containment check for .nsgo directory on SaveGraphLayout / LoadGraphLayout.
	ed, dir := newTestProjectEditor(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, ".nsgo")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := ed.SaveGraphLayout("anim/hero.animgraph.yaml", pos); err == nil {
		t.Fatal("expected SaveGraphLayout to refuse symlinked .nsgo directory")
	}
	if loaded := ed.LoadGraphLayout("anim/hero.animgraph.yaml"); loaded != nil {
		t.Fatalf("expected LoadGraphLayout to refuse symlinked .nsgo directory, got %v", loaded)
	}

	// Multi-node atomic deletion via Delete key on Yarn canvas removes all selected nodes in one undo step.
	if err := ed.OpenYarnText(sampleYarnText); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddYarnPassage("Extra1", "", "One."); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddYarnPassage("Extra2", "", "Two."); err != nil {
		t.Fatal(err)
	}
	ed.YarnCanvas().SelectNode("Extra1")
	ed.YarnCanvas().ToggleSelectNode("Extra2")
	desktopEnv := nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Dark: true, Locale: "en-US"})
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rev := core.NewSignal(cx, uint64(0))
		return editor.YarnPanelView(cx, ed, rev)
	}, nsgotest.Size(1120, 500), desktopEnv)
	app.Focus("id:yarn-canvas-wrap")
	app.Key("Delete")
	if len(ed.YarnDoc().Passages) != 3 {
		t.Fatalf("expected multi-node Delete to remove both Extra1 and Extra2 in one step, got %d passages", len(ed.YarnDoc().Passages))
	}
	ed.Undo()
	if len(ed.YarnDoc().Passages) != 5 {
		t.Fatalf("expected single Undo to restore both deleted passages, got %d passages", len(ed.YarnDoc().Passages))
	}

	// Verify unsavedMemo reflects AnimGraphDirty, BehaviorTreeDirty, and YarnDirty in the editor toolbar/title.
	edUnsaved, _ := newTestProjectEditor(t)
	_ = edUnsaved.SetAutoSave(false)
	fullApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, edUnsaved)
	}, nsgotest.Size(1280, 760), desktopEnv)
	fullApp.Settle()
	if fullApp.Exists("id:toolbar-unsaved") || strings.Contains(fullApp.Title, "*") {
		t.Fatalf("expected clean editor without unsaved marker, title=%q", fullApp.Title)
	}
	fullApp.Post(func() {
		if err := edUnsaved.OpenYarnText(sampleYarnText); err != nil {
			t.Error(err)
			return
		}
		if err := edUnsaved.AddYarnPassage("DirtyCheck", "", "Hi."); err != nil {
			t.Error(err)
		}
	})
	fullApp.Settle()
	if !fullApp.Exists("id:toolbar-unsaved") || !strings.Contains(fullApp.Title, "*") {
		t.Fatalf("expected unsavedMemo to show unsaved marker for dirty Yarn doc, marker=%v title=%q", fullApp.Exists("id:toolbar-unsaved"), fullApp.Title)
	}
	fullApp.Post(func() {
		edUnsaved.CloseYarn()
		if err := edUnsaved.OpenBehaviorTreeYAML([]byte(sampleBTYAML)); err != nil {
			t.Error(err)
			return
		}
		var flagDefault any = true
		if err := edUnsaved.AddBTBlackboardKey(ai.BTBlackboardKeyDoc{Key: "flag", Type: "bool", Default: &flagDefault}); err != nil {
			t.Error(err)
		}
	})
	fullApp.Settle()
	if !fullApp.Exists("id:toolbar-unsaved") || !strings.Contains(fullApp.Title, "*") {
		t.Fatalf("expected unsavedMemo to show unsaved marker for dirty Behavior Tree doc, marker=%v title=%q", fullApp.Exists("id:toolbar-unsaved"), fullApp.Title)
	}
	fullApp.Post(func() {
		edUnsaved.CloseBehaviorTree()
		if err := edUnsaved.OpenAnimGraphYAML([]byte(sampleAnimGraphYAML)); err != nil {
			t.Error(err)
			return
		}
		if err := edUnsaved.AddAnimGraphState("locomotion", resource.AnimGraphState{Name: "Sprint", Clip: "sprint"}); err != nil {
			t.Error(err)
		}
	})
	fullApp.Settle()
	if !fullApp.Exists("id:toolbar-unsaved") || !strings.Contains(fullApp.Title, "*") {
		t.Fatalf("expected unsavedMemo to show unsaved marker for dirty AnimGraph doc, marker=%v title=%q", fullApp.Exists("id:toolbar-unsaved"), fullApp.Title)
	}
}
