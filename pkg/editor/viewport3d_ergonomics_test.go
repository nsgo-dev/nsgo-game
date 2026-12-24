package editor_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMarquee3DFrustumPerspectiveAndOrthographic(t *testing.T) {
	const w, h float32 = 640, 360

	makeScene := func(t *testing.T) *editor.Editor {
		t.Helper()
		doc := &sceneformat.SceneDoc{
			Version:         sceneformat.CurrentVersion,
			Name:            "Marquee3D",
			VirtualWidth:    640,
			VirtualHeight:   360,
			BackgroundColor: "#141824",
			Layers: []sceneformat.LayerDoc{
				{
					Name:  "world",
					Space: sceneformat.SpaceWorld,
					Order: 0,
					Objects: []sceneformat.ObjectDoc{
						{ID: "left_box", Name: "Left", X: -40, Y: 0, PosZ: 0, Depth: 16},
						{ID: "center_box", Name: "Center", X: 0, Y: 0, PosZ: 0, Depth: 16},
						{ID: "right_box", Name: "Right", X: 40, Y: 0, PosZ: 0, Depth: 16},
						// Directly behind the camera at +Z = 300 (camera sits at +Z = 200 looking toward -Z).
						{ID: "behind_box", Name: "Behind", X: 0, Y: 0, PosZ: 300, Depth: 16},
						{ID: "hidden_box", Name: "Hidden", X: 0, Y: 0, PosZ: 5, Depth: 16},
						{ID: "locked_box", Name: "Locked", X: 0, Y: 0, PosZ: -5, Depth: 16},
					},
				},
				{
					Name:    "hidden_layer",
					Space:   sceneformat.SpaceWorld,
					Order:   1,
					Visible: sceneformat.Bool(false),
					Objects: []sceneformat.ObjectDoc{
						{ID: "hidden_layer_box", X: 0, Y: 0, PosZ: 0, Depth: 16},
					},
				},
				{
					Name:  "locked_layer",
					Space: sceneformat.SpaceWorld,
					Order: 2,
					Objects: []sceneformat.ObjectDoc{
						{ID: "locked_layer_box", X: 0, Y: 0, PosZ: 0, Depth: 16},
					},
				},
				{
					Name:  "hud",
					Space: sceneformat.SpaceScreen,
					Order: 3,
					Objects: []sceneformat.ObjectDoc{
						{ID: "hud_item", X: 0, Y: 0, PosZ: 0, Depth: 16},
					},
				},
			},
		}
		ed, err := editor.New(doc, testResolver())
		if err != nil {
			t.Fatalf("editor.New: %v", err)
		}
		ed.SetViewMode(editor.ViewMode3D)
		ed.SetObjectHidden("hidden_box", true)
		ed.SetObjectLocked("locked_box", true)
		ed.SetLayerLocked("locked_layer", true)
		return ed
	}

	for _, ortho := range []bool{false, true} {
		name := "perspective"
		if ortho {
			name = "orthographic"
		}
		t.Run(name, func(t *testing.T) {
			ed := makeScene(t)
			ed.Camera3D = editor.OrbitCamera3D{
				Target:       [3]float32{0, 0, 0},
				Yaw:          0,
				Pitch:        0,
				Distance:     200,
				FOV:          float32(math.Pi / 3),
				Near:         0.5,
				Far:          500,
				Orthographic: ortho,
			}

			// Full-screen marquee must select ONLY left_box, center_box, right_box —
			// NEVER behind_box, hidden_box, locked_box, hidden_layer_box, locked_layer_box, or hud_item.
			got := ed.SelectMarquee3D(0, 0, w, h, w, h, false, false, editor.MarqueeEnclose)
			want := []string{"left_box", "center_box", "right_box"}
			if !slices.Equal(got, want) {
				t.Fatalf("full-screen enclose selected %v, want %v", got, want)
			}

			// Project center_box to build a tight rect around center_box only.
			cx, cy, _, vis := ed.Camera3D.Project([3]float32{0, 0, 0}, w, h)
			if !vis {
				t.Fatal("center_box not visible")
			}
			// Small rect overlapping center_box center: Touch selects it, Enclose does not.
			touchGot := ed.SelectMarquee3D(cx-3, cy-3, cx+3, cy+3, w, h, false, false, editor.MarqueeTouch)
			if !slices.Equal(touchGot, []string{"center_box"}) {
				t.Fatalf("tight touch selected %v, want [center_box]", touchGot)
			}
			encloseGot := ed.SelectMarquee3D(cx-3, cy-3, cx+3, cy+3, w, h, false, false, editor.MarqueeEnclose)
			if len(encloseGot) != 0 {
				t.Fatalf("tight enclose selected %v, want empty", encloseGot)
			}

			// Additive (Shift) and Toggle (Mod) selection.
			lx, ly, _, _ := ed.Camera3D.Project([3]float32{-40, 0, 0}, w, h)
			rx, ry, _, _ := ed.Camera3D.Project([3]float32{40, 0, 0}, w, h)
			ed.SelectMarquee3D(lx-40, ly-40, lx+40, ly+40, w, h, false, false, editor.MarqueeEnclose)
			if !slices.Equal(ed.SelectedIDs(), []string{"left_box"}) {
				t.Fatalf("left enclose = %v, want [left_box]", ed.SelectedIDs())
			}
			ed.SelectMarquee3D(rx-40, ry-40, rx+40, ry+40, w, h, true, false, editor.MarqueeEnclose)
			if !slices.Equal(ed.SelectedIDs(), []string{"left_box", "right_box"}) {
				t.Fatalf("additive right enclose = %v, want [left_box right_box]", ed.SelectedIDs())
			}
			ed.SelectMarquee3D(lx-40, ly-40, cx+40, cy+40, w, h, false, true, editor.MarqueeEnclose)
			if !slices.Equal(ed.SelectedIDs(), []string{"right_box", "center_box"}) {
				t.Fatalf("toggle left+center enclose = %v, want [right_box center_box]", ed.SelectedIDs())
			}

			// Tiny interactive drag (< 4 px) falls back to single-object picking.
			ed.ClearSelection()
			if !ed.BeginMarquee3D(cx, cy, w, h) {
				t.Fatal("BeginMarquee3D returned false")
			}
			ed.UpdateMarquee3D(cx+1, cy+1, editor.MarqueeEnclose)
			if !ed.Marquee3DActive() {
				t.Fatal("Marquee3DActive = false during drag")
			}
			if _, ok := ed.Marquee3DRect(); !ok {
				t.Fatal("Marquee3DRect returned false during drag")
			}
			ed.EndMarquee3D()
			if ed.SelectedID != "center_box" {
				t.Fatalf("tiny marquee fallback selected %q, want center_box", ed.SelectedID)
			}

			// CancelMarquee3D preserves existing selection.
			if !ed.BeginMarquee3D(0, 0, w, h) {
				t.Fatal("BeginMarquee3D returned false")
			}
			ed.UpdateMarquee3D(w, h, editor.MarqueeEnclose)
			if !ed.CancelMarquee3D() || ed.Marquee3DActive() {
				t.Fatal("CancelMarquee3D did not cancel active marquee")
			}
			if !slices.Equal(ed.SelectedIDs(), []string{"center_box"}) {
				t.Fatalf("selection changed after CancelMarquee3D: %v", ed.SelectedIDs())
			}
		})
	}
}

func TestQuadViewAndSplitLayoutPanesAndSync(t *testing.T) {
	ed := newTest3DEditor(t, sceneformat.ObjectDoc{ID: "crate", Name: "Crate", Mesh: "box", X: 2, Y: 0.5, PosZ: -1})
	if ed.Viewport3DLayout() != editor.Viewport3DLayoutSingle || ed.Viewport3DPaneCount() != 1 {
		t.Fatalf("default layout = %v (%d panes), want Single (1)", ed.Viewport3DLayout(), ed.Viewport3DPaneCount())
	}

	// Cycle layout: Single -> Split -> Quad -> Single.
	ed.CycleViewport3DLayout()
	if ed.Viewport3DLayout() != editor.Viewport3DLayoutSplit || ed.Viewport3DPaneCount() != 2 {
		t.Fatalf("after 1st cycle: layout=%v panes=%d", ed.Viewport3DLayout(), ed.Viewport3DPaneCount())
	}
	ed.CycleViewport3DLayout()
	if ed.Viewport3DLayout() != editor.Viewport3DLayoutQuad || ed.Viewport3DPaneCount() != 4 {
		t.Fatalf("after 2nd cycle: layout=%v panes=%d", ed.Viewport3DLayout(), ed.Viewport3DPaneCount())
	}

	// Verify quad pane camera defaults: 0=Perspective, 1=Top ortho, 2=Front ortho, 3=Right ortho.
	c0 := ed.Viewport3DPaneCamera(0)
	c1 := ed.Viewport3DPaneCamera(1)
	c2 := ed.Viewport3DPaneCamera(2)
	c3 := ed.Viewport3DPaneCamera(3)
	if c0.Orthographic {
		t.Fatal("pane 0 should default to perspective")
	}
	for idx, tc := range []struct {
		cam  editor.OrbitCamera3D
		view editor.View3D
	}{
		{c1, editor.View3DTop},
		{c2, editor.View3DFront},
		{c3, editor.View3DRight},
	} {
		v, ok := tc.cam.AxisView()
		if !tc.cam.Orthographic || !ok || v != tc.view {
			t.Fatalf("pane %d camera ortho=%v axis=(%v,%v), want ortho %v", idx+1, tc.cam.Orthographic, v, ok, tc.view)
		}
	}

	// Independent per-pane navigation: orbiting/panning/zooming pane 1 must not change pane 0, 2, or 3.
	ed.OrbitViewport3DPane(1, 0.25, -0.1)
	ed.PanViewport3DPane(1, 20, -10, 360)
	ed.ZoomViewport3DPane(1, 1.5)
	if ed.Viewport3DPaneCamera(0) != c0 || ed.Viewport3DPaneCamera(2) != c2 || ed.Viewport3DPaneCamera(3) != c3 {
		t.Fatal("navigating pane 1 disturbed another pane's camera")
	}
	if ed.Viewport3DPaneCamera(1) == c1 {
		t.Fatal("navigating pane 1 did not move pane 1's camera")
	}

	// Switching active pane swaps Editor.Camera3D cleanly.
	if !ed.SetActiveViewport3DPane(2) || ed.ActiveViewport3DPane() != 2 {
		t.Fatalf("SetActiveViewport3DPane(2) failed: active=%d", ed.ActiveViewport3DPane())
	}
	if ed.Camera3D != c2 {
		t.Fatalf("Camera3D after activating pane 2 = %+v, want %+v", ed.Camera3D, c2)
	}

	// Synchronized scene edits across all 4 panes: moving crate changes drawing output in all 4 panes.
	sz := core.Size{Width: 320, Height: 180}
	beforeOps := make([]string, 4)
	for p := range 4 {
		d := &core.Drawing{}
		ed.DrawViewport3DPane(p, d, sz)
		if len(d.Ops) == 0 {
			t.Fatalf("pane %d drew 0 ops", p)
		}
		beforeOps[p] = fmt.Sprintf("%#v", d.Ops)
	}
	ed.SelectObject("crate")
	if err := ed.SetSelectedX(15); err != nil {
		t.Fatalf("SetSelectedX: %v", err)
	}
	for p := range 4 {
		d := &core.Drawing{}
		ed.DrawViewport3DPane(p, d, sz)
		if len(d.Ops) == 0 {
			t.Fatalf("pane %d drew 0 ops after edit", p)
		}
		if fmt.Sprintf("%#v", d.Ops) == beforeOps[p] {
			t.Fatalf("pane %d drawing did not update after moving crate", p)
		}
	}

	// Mounted UI verifies quad-view panes appear and switching back to Single restores pane 0 cleanly.
	app := start3DViewport(t, ed)
	for p := range 4 {
		if app.Find("id:view3d-pane-"+string(rune('0'+p))) == nil {
			t.Fatalf("quad pane %d node missing", p)
		}
	}
	app.Post(func() { ed.SetViewport3DLayout(editor.Viewport3DLayoutSingle) })
	app.Settle()
	if ed.ActiveViewport3DPane() != 0 || ed.Camera3D != c0 {
		t.Fatalf("returning to Single layout gave active=%d cam=%+v, want active=0 cam=%+v", ed.ActiveViewport3DPane(), ed.Camera3D, c0)
	}
}

func TestDropSelectedToGround3DAndNormalAlignment(t *testing.T) {
	// Floor box at Y=0 (height 1 -> top at Y=0.5), locked (must still catch dropped objects).
	// Ramp box at X=10 tilted 30 deg around X.
	// Two selected cubes hovering above the floor, stacked vertically so we prove selected objects exclude each other.
	ed := newTest3DEditor(t,
		sceneformat.ObjectDoc{
			ID:     "floor",
			Name:   "Floor",
			Mesh:   "box",
			X:      0,
			Y:      0,
			PosZ:   0,
			ScaleX: sceneformat.Float32(10),
			ScaleY: sceneformat.Float32(1),
			ScaleZ: sceneformat.Float32(10),
		},
		sceneformat.ObjectDoc{
			ID:     "ramp",
			Name:   "Ramp",
			Mesh:   "box",
			X:      10,
			Y:      0,
			PosZ:   0,
			RotX:   float32(math.Pi / 6), // 30 deg tilt
			ScaleX: sceneformat.Float32(6),
			ScaleY: sceneformat.Float32(1),
			ScaleZ: sceneformat.Float32(6),
		},
		sceneformat.ObjectDoc{ID: "box_low", Name: "BoxLow", Mesh: "box", X: 0, Y: 4, PosZ: 0},
		sceneformat.ObjectDoc{ID: "box_high", Name: "BoxHigh", Mesh: "box", X: 0, Y: 9, PosZ: 0},
		sceneformat.ObjectDoc{ID: "box_ramp", Name: "BoxRamp", Mesh: "box", X: 10, Y: 6, PosZ: 0},
	)
	ed.SetObjectLocked("floor", true)
	ed.SelectObjects([]string{"box_low", "box_high"})
	histBefore := ed.History.Len()

	if err := ed.DropSelectedToGround3D(false); err != nil {
		t.Fatalf("DropSelectedToGround3D(false): %v", err)
	}
	if ed.History.Len() != histBefore+1 {
		t.Fatalf("History.Len() = %d, want %d (single undoable step)", ed.History.Len(), histBefore+1)
	}
	// Both boxes have height 1 (half-height 0.5) and floor top is at Y=0.5 -> both centers land at Y=1.0.
	low, _, _ := ed.FindObject("box_low")
	high, _, _ := ed.FindObject("box_high")
	assertNear32(t, "box_low.Y", low.Y, 1.0, 1e-2)
	assertNear32(t, "box_high.Y", high.Y, 1.0, 1e-2)

	// Single Undo restores both boxes to their pre-drop heights.
	if !ed.Undo() {
		t.Fatal("Undo returned false")
	}
	low, _, _ = ed.FindObject("box_low")
	high, _, _ = ed.FindObject("box_high")
	assertNear32(t, "box_low.Y after Undo", low.Y, 4.0, 1e-3)
	assertNear32(t, "box_high.Y after Undo", high.Y, 9.0, 1e-3)

	// Drop onto tilted ramp with alignNormal = true aligns local +Y with ramp normal.
	ed.SelectObject("box_ramp")
	if err := ed.DropSelectedToGround3D(true); err != nil {
		t.Fatalf("DropSelectedToGround3D(true): %v", err)
	}
	rampBox, _, _ := ed.FindObject("box_ramp")
	assertNear32(t, "box_ramp.RotX aligned to 30deg ramp", rampBox.RotX, float32(math.Pi/6), 0.03)
	if !(rampBox.Y < 5.0) {
		t.Fatalf("box_ramp.Y = %v, expected it to drop onto ramp surface", rampBox.Y)
	}
	if !ed.Undo() {
		t.Fatal("Undo after align drop returned false")
	}
	rampBox, _, _ = ed.FindObject("box_ramp")
	assertNear32(t, "box_ramp.RotX restored", rampBox.RotX, 0, 1e-4)
	assertNear32(t, "box_ramp.Y restored", rampBox.Y, 6, 1e-4)

	// Command CmdDropToGround3D is registered with shortcut "end" and runs cleanly.
	ed.SelectObject("box_low")
	if err := ed.ExecuteCommand(editor.CmdDropToGround3D); err != nil {
		t.Fatalf("ExecuteCommand(CmdDropToGround3D): %v", err)
	}
	low, _, _ = ed.FindObject("box_low")
	assertNear32(t, "box_low.Y after CmdDropToGround3D", low.Y, 1.0, 1e-2)
}

func TestVertexSnapDrag3DMeshAndAABBFallback(t *testing.T) {
	const w, h float32 = 640, 360

	// 1. Mesh-to-mesh vertex snap: two unit boxes, snap right-front-bottom corner of src onto left-front-bottom corner of dst.
	ed := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "src", Name: "Src", Mesh: "box", X: -4, Y: 0, PosZ: 0},
		sceneformat.ObjectDoc{ID: "dst", Name: "Dst", Mesh: "box", X: 4, Y: 0, PosZ: 0},
	)
	ed.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        0.3,
		Distance:     20,
		FOV:          float32(math.Pi / 3),
		Near:         0.1,
		Far:          500,
		Orthographic: true,
	}
	ed.SelectObject("src")

	// Src's +X,-Y,+Z corner is (-3.5, -0.5, 0.5); Dst's -X,-Y,+Z corner is (3.5, -0.5, 0.5).
	sx0, sy0, _, vis0 := ed.Camera3D.Project([3]float32{-3.5, -0.5, 0.5}, w, h)
	tx, ty, _, vis1 := ed.Camera3D.Project([3]float32{3.5, -0.5, 0.5}, w, h)
	if !vis0 || !vis1 {
		t.Fatal("snap corners not visible")
	}

	if !ed.BeginVertexSnapDrag3D(sx0, sy0, w, h) {
		t.Fatal("BeginVertexSnapDrag3D returned false")
	}
	if !ed.VertexSnapDragging3D() {
		t.Fatal("VertexSnapDragging3D = false")
	}
	ed.UpdateVertexSnapDrag3D(tx, ty)
	_, targetPt, hasTarget := ed.VertexSnapPreview3D()
	if !hasTarget {
		t.Fatal("expected VertexSnapPreview3D hasTarget=true")
	}
	assertNear32(t, "targetPt.X", targetPt[0], 3.5, 0.05)

	histBefore := ed.History.Len()
	if !ed.EndVertexSnapDrag3D() {
		t.Fatal("EndVertexSnapDrag3D returned false")
	}
	if ed.History.Len() != histBefore+1 {
		t.Fatalf("History.Len() = %d, want %d", ed.History.Len(), histBefore+1)
	}
	src, _, _ := ed.FindObject("src")
	// Snapping src's +X corner (-3.5) to dst's -X corner (+3.5) shifts src by +7 -> src.X == +3.0 (flush against dst!).
	assertNear32(t, "src.X flush against dst", src.X, 3.0, 0.05)

	if !ed.Undo() {
		t.Fatal("Undo after vertex snap failed")
	}
	src, _, _ = ed.FindObject("src")
	assertNear32(t, "src.X restored after Undo", src.X, -4.0, 1e-3)

	// 2. Fallback to AABB corners when objects have no mesh/model.
	edFallback := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "m1", X: -20, Y: 0, PosZ: 0, Depth: 10},
		sceneformat.ObjectDoc{ID: "m2", X: 20, Y: 0, PosZ: 0, Depth: 10},
	)
	verts := edFallback.ObjectWorldVertices3D("m1")
	if len(verts) != 8 {
		t.Fatalf("AABB fallback vertex count = %d, want 8", len(verts))
	}
	edFallback.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        0.2,
		Distance:     120,
		FOV:          float32(math.Pi / 3),
		Near:         0.5,
		Far:          2000,
		Orthographic: true,
	}
	edFallback.SelectObject("m1")
	c1 := edFallback.ObjectCorners3D(func() *sceneformat.ObjectDoc { o, _, _ := edFallback.FindObject("m1"); return o }())
	c2 := edFallback.ObjectCorners3D(func() *sceneformat.ObjectDoc { o, _, _ := edFallback.FindObject("m2"); return o }())
	fx0, fy0, _, _ := edFallback.Camera3D.Project(c1[1], w, h)
	fx1, fy1, _, _ := edFallback.Camera3D.Project(c2[0], w, h)
	if !edFallback.BeginVertexSnapDrag3D(fx0, fy0, w, h) {
		t.Fatal("fallback BeginVertexSnapDrag3D failed")
	}
	edFallback.UpdateVertexSnapDrag3D(fx1, fy1)
	if !edFallback.EndVertexSnapDrag3D() {
		t.Fatal("fallback EndVertexSnapDrag3D failed")
	}
	m1, _, _ := edFallback.FindObject("m1")
	if !(math.Abs(float64(m1.X-(-20))) >= 1) {
		t.Fatalf("fallback vertex snap did not move m1: X=%v", m1.X)
	}

	// V-hold activates VertexSnapActive transiently without flipping persistent SnapVertex.
	ed.SetSnapVertex(false)
	ed.SetVertexSnapHold(true)
	if !ed.VertexSnapActive() || ed.SnapVertex {
		t.Fatalf("V-hold state wrong: active=%v persistent=%v", ed.VertexSnapActive(), ed.SnapVertex)
	}
	ed.SetVertexSnapHold(false)
	if ed.VertexSnapActive() {
		t.Fatal("VertexSnapActive still true after releasing V-hold")
	}
}

func TestGizmoPivot3DMedianIndividualAndActive(t *testing.T) {
	const w, h float32 = 640, 360

	runMultiRotate := func(t *testing.T, pivot editor.GizmoPivot3D) (a, b sceneformat.ObjectDoc) {
		t.Helper()
		ed := newTest3DEditor(t,
			sceneformat.ObjectDoc{ID: "a", Name: "A", X: -20, Y: 0, PosZ: 0, Depth: 10},
			sceneformat.ObjectDoc{ID: "b", Name: "B", X: 20, Y: 0, PosZ: 0, Depth: 10},
		)
		ed.Camera3D = editor.OrbitCamera3D{
			Target:       [3]float32{0, 0, 0},
			Yaw:          0,
			Pitch:        float32(math.Pi / 2), // Top view looking straight down -Y
			Distance:     200,
			FOV:          float32(math.Pi / 3),
			Near:         0.5,
			Far:          5000,
			Orthographic: true,
		}
		ed.SelectObjectsWithPrimary([]string{"a", "b"}, "a")
		ed.SetGizmoMode3D(editor.Gizmo3DRotate)
		ed.SetGizmoSpace3D(editor.GizmoSpaceGlobal)
		ed.SetGizmoPivot3D(pivot)

		origin := [3]float32{0, 0, 0}
		if pivot == editor.GizmoPivotActive {
			origin = [3]float32{-20, 0, 0}
		}
		// Rotate +90 deg around +Y (from +X toward -Z in right-handed Y-up).
		p0 := [3]float32{origin[0] + 30, 0, origin[2]}
		p1 := [3]float32{origin[0], 0, origin[2] - 30}
		sx0, sy0, _, _ := ed.Camera3D.Project(p0, w, h)
		sx1, sy1, _, _ := ed.Camera3D.Project(p1, w, h)
		if !ed.BeginGizmoDragAxis3D(editor.Axis3DY, sx0, sy0, w, h) {
			t.Fatalf("pivot %v: BeginGizmoDragAxis3D failed", pivot)
		}
		ed.UpdateGizmoDrag3D(sx1, sy1)
		if !ed.EndGizmoDrag3D() {
			t.Fatalf("pivot %v: EndGizmoDrag3D returned false", pivot)
		}
		oa, _, _ := ed.FindObject("a")
		ob, _, _ := ed.FindObject("b")
		return *oa, *ob
	}

	// Median: both objects orbit around centroid (0,0,0) by +90 deg around Y:
	// (-20,0,0) -> (0,0,+20) and (+20,0,0) -> (0,0,-20).
	medA, medB := runMultiRotate(t, editor.GizmoPivotMedian)
	assertNear32(t, "Median A.X", medA.X, 0, 0.5)
	assertNear32(t, "Median A.PosZ", medA.PosZ, 20, 0.5)
	assertNear32(t, "Median B.X", medB.X, 0, 0.5)
	assertNear32(t, "Median B.PosZ", medB.PosZ, -20, 0.5)
	assertNear32(t, "Median A.RotY", medA.RotY, float32(math.Pi/2), 0.05)
	assertNear32(t, "Median B.RotY", medB.RotY, float32(math.Pi/2), 0.05)

	// Individual: each object rotates around its OWN origin — positions stay unchanged, RotY rotates!
	indA, indB := runMultiRotate(t, editor.GizmoPivotIndividual)
	assertNear32(t, "Individual A.X", indA.X, -20, 1e-3)
	assertNear32(t, "Individual A.PosZ", indA.PosZ, 0, 1e-3)
	assertNear32(t, "Individual B.X", indB.X, 20, 1e-3)
	assertNear32(t, "Individual B.PosZ", indB.PosZ, 0, 1e-3)
	assertNear32(t, "Individual A.RotY", indA.RotY, float32(math.Pi/2), 0.05)
	assertNear32(t, "Individual B.RotY", indB.RotY, float32(math.Pi/2), 0.05)

	// Active: primary object A stays fixed at (-20, 0, 0), B orbits A at radius 40 -> (-20, 0, -40).
	actA, actB := runMultiRotate(t, editor.GizmoPivotActive)
	assertNear32(t, "Active A.X", actA.X, -20, 0.5)
	assertNear32(t, "Active A.PosZ", actA.PosZ, 0, 0.5)
	assertNear32(t, "Active B.X", actB.X, -20, 0.5)
	assertNear32(t, "Active B.PosZ", actB.PosZ, -40, 0.5)
	assertNear32(t, "Active A.RotY", actA.RotY, float32(math.Pi/2), 0.05)
	assertNear32(t, "Active B.RotY", actB.RotY, float32(math.Pi/2), 0.05)

	// Individual Scale also scales each object in place without shifting positions.
	edScale := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "a", X: -20, Depth: 10},
		sceneformat.ObjectDoc{ID: "b", X: 20, Depth: 10},
	)
	edScale.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        float32(math.Pi / 2),
		Distance:     200,
		FOV:          float32(math.Pi / 3),
		Near:         0.5,
		Far:          5000,
		Orthographic: true,
	}
	edScale.SelectObjectsWithPrimary([]string{"a", "b"}, "a")
	edScale.SetGizmoMode3D(editor.Gizmo3DScale)
	edScale.SetGizmoPivot3D(editor.GizmoPivotIndividual)
	sx0, sy0, _, _ := edScale.Camera3D.Project([3]float32{20, 0, 0}, w, h)
	sx1, sy1, _, _ := edScale.Camera3D.Project([3]float32{50, 0, 0}, w, h)
	if !edScale.BeginGizmoDragAxis3D(editor.Axis3DX, sx0, sy0, w, h) {
		t.Fatal("Individual Scale BeginGizmoDragAxis3D failed")
	}
	edScale.UpdateGizmoDrag3D(sx1, sy1)
	if !edScale.EndGizmoDrag3D() {
		t.Fatal("Individual Scale EndGizmoDrag3D failed")
	}
	sa, _, _ := edScale.FindObject("a")
	sb, _, _ := edScale.FindObject("b")
	assertNear32(t, "Individual Scale A.X unchanged", sa.X, -20, 1e-3)
	assertNear32(t, "Individual Scale B.X unchanged", sb.X, 20, 1e-3)
	if sa.ScaleX == nil || !(*sa.ScaleX > 1.0) || sb.ScaleX == nil || !(*sb.ScaleX > 1.0) {
		t.Fatalf("Individual Scale did not scale both objects: a=%v b=%v", sa.ScaleX, sb.ScaleX)
	}
}

func TestCameraBookmarks3DSaveRecallClearAndViewStatePersistence(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	gameYAML := "version: 2\nname: Bookmarks\nid: dev.example.bookmarks\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	sceneYAML := "version: 4\nname: Main\nlayers:\n  - name: world\n    objects:\n      - id: cube\n        mesh: box\n"
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	ed.SetViewMode(editor.ViewMode3D)

	// Out-of-range slots are rejected.
	if ed.SaveCameraBookmark3D(0) || ed.SaveCameraBookmark3D(10) || ed.RecallCameraBookmark3D(0) || ed.ClearCameraBookmark3D(10) {
		t.Fatal("out-of-range bookmark slots were accepted")
	}

	cam1 := editor.OrbitCamera3D{Target: [3]float32{1, 2, 3}, Yaw: 1.2, Pitch: 0.4, Distance: 50, FOV: 1.0, Near: 0.5, Far: 2000}
	cam9 := editor.OrbitCamera3D{Target: [3]float32{-5, 8, -2}, Yaw: 0, Pitch: float32(math.Pi / 2), Distance: 120, FOV: 1.0, Near: 0.5, Far: 4000, Orthographic: true}

	ed.Camera3D = cam1
	if !ed.SaveCameraBookmark3D(1) {
		t.Fatal("SaveCameraBookmark3D(1) failed")
	}
	ed.Camera3D = cam9
	if !ed.SaveCameraBookmark3D(9) {
		t.Fatal("SaveCameraBookmark3D(9) failed")
	}
	ed.Camera3D = editor.DefaultOrbitCamera3D()

	// Recall slots 1 and 9 via methods and commands.
	if !ed.RecallCameraBookmark3D(1) || ed.Camera3D != cam1 {
		t.Fatalf("RecallCameraBookmark3D(1) = %+v, want %+v", ed.Camera3D, cam1)
	}
	if err := ed.ExecuteCommand(editor.CmdRecallCameraBookmark3D(9)); err != nil || ed.Camera3D != cam9 {
		t.Fatalf("CmdRecallCameraBookmark3D(9) err=%v cam=%+v, want %+v", err, ed.Camera3D, cam9)
	}

	// Persist viewstate and reopen in a fresh Editor instance.
	if err := ed.SaveViewState(); err != nil {
		t.Fatalf("SaveViewState: %v", err)
	}

	ed2, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed2.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject (reopen): %v", err)
	}
	got1, ok1 := ed2.CameraBookmark3D(1)
	got9, ok9 := ed2.CameraBookmark3D(9)
	if !ok1 || got1 != cam1 {
		t.Fatalf("reopened bookmark 1 = (%+v, %v), want (%+v, true)", got1, ok1, cam1)
	}
	if !ok9 || got9 != cam9 {
		t.Fatalf("reopened bookmark 9 = (%+v, %v), want (%+v, true)", got9, ok9, cam9)
	}

	// Clear bookmark 1, save, and verify it stays cleared on reopen.
	if !ed2.ClearCameraBookmark3D(1) {
		t.Fatal("ClearCameraBookmark3D(1) failed")
	}
	if ed2.RecallCameraBookmark3D(1) {
		t.Fatal("cleared bookmark 1 still recalled")
	}
	if err := ed2.SaveViewState(); err != nil {
		t.Fatalf("SaveViewState after clear: %v", err)
	}
	ed3, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed3.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject (3rd): %v", err)
	}
	if _, ok := ed3.CameraBookmark3D(1); ok {
		t.Fatal("cleared bookmark 1 reappeared after reopen")
	}
	if got9b, ok := ed3.CameraBookmark3D(9); !ok || got9b != cam9 {
		t.Fatalf("bookmark 9 after reopen = (%+v, %v), want (%+v, true)", got9b, ok, cam9)
	}

	// Verify UI keyboard shortcut save/recall doesn't clash with axis views (1 / ctrl+1).
	ed3.SetViewMode(editor.ViewMode3D)
	app := start3DViewport(t, ed3)
	app.Key("1")
	if v, ok := ed3.Camera3D.AxisView(); !ok || v != editor.View3DFront {
		t.Fatalf("key '1' turned to (%v,%v), want Front", v, ok)
	}
	app.Key("alt+shift+9")
	app.Advance(20 * time.Millisecond)
	if ed3.Camera3D != cam9 {
		t.Fatalf("alt+shift+9 camera = %+v, want %+v", ed3.Camera3D, cam9)
	}
}

func TestSnapVertexDuringGizmoTranslateDrag3DSingleStep(t *testing.T) {
	const w, h float32 = 640, 360
	ed := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "src", Name: "Src", Mesh: "box", X: -4, Y: 0, PosZ: 0},
		sceneformat.ObjectDoc{ID: "dst", Name: "Dst", Mesh: "box", X: 4, Y: 0, PosZ: 0},
	)
	ed.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        0.25,
		Distance:     20,
		FOV:          float32(math.Pi / 3),
		Near:         0.1,
		Far:          500,
		Orthographic: true,
	}
	ed.SelectObject("src")
	ed.SetGizmoMode3D(editor.Gizmo3DTranslate)
	ed.SetSnapVertex(true)

	sx0, sy0, _, vis0 := ed.Camera3D.Project([3]float32{-4, 0, 0}, w, h)
	// Dst's -X,-Y,+Z corner is at (3.5, -0.5, 0.5).
	tx, ty, _, vis1 := ed.Camera3D.Project([3]float32{3.5, -0.5, 0.5}, w, h)
	if !vis0 || !vis1 {
		t.Fatal("points not visible")
	}

	if !ed.BeginGizmoDragAxis3D(editor.Axis3DX, sx0, sy0, w, h) {
		t.Fatal("BeginGizmoDragAxis3D failed")
	}
	// Single-step update must use current (tx, ty), not stale st.lastSX/st.lastSY.
	ed.UpdateGizmoDrag3D(tx, ty)
	src, _, _ := ed.FindObject("src")
	assertNear32(t, "src.X snapped on first UpdateGizmoDrag3D", src.X, 3.5, 0.05)
	assertNear32(t, "src.Y constrained to Axis3DX", src.Y, 0, 1e-4)

	histBefore := ed.History.Len()
	if !ed.EndGizmoDrag3D() {
		t.Fatal("EndGizmoDrag3D returned false")
	}
	if ed.History.Len() != histBefore+1 {
		t.Fatalf("History.Len() = %d, want %d", ed.History.Len(), histBefore+1)
	}
	if !ed.Undo() {
		t.Fatal("Undo failed")
	}
	src, _, _ = ed.FindObject("src")
	assertNear32(t, "src.X after Undo", src.X, -4, 1e-3)
	if !ed.Redo() {
		t.Fatal("Redo failed")
	}
	src, _, _ = ed.FindObject("src")
	assertNear32(t, "src.X after Redo", src.X, 3.5, 0.05)
}

func TestDropSelectedToGround3DParentedSelfExclusionFallbackAndTerrain(t *testing.T) {
	// 1. Parented object (translated, rotated 90 deg around Y, scaled 2x), child-of-selected self-exclusion, and PlaceHeight3D fallback.
	ed := newTest3DEditor(t,
		sceneformat.ObjectDoc{
			ID:     "floor",
			Mesh:   "box",
			X:      10,
			Y:      0,
			PosZ:   0,
			ScaleX: sceneformat.Float32(10),
			ScaleY: sceneformat.Float32(1),
			ScaleZ: sceneformat.Float32(10),
		},
		sceneformat.ObjectDoc{
			ID:     "parent",
			X:      10,
			Y:      2,
			PosZ:   0,
			RotY:   float32(math.Pi / 2),
			ScaleX: sceneformat.Float32(2),
			ScaleY: sceneformat.Float32(2),
			ScaleZ: sceneformat.Float32(2),
			Children: []sceneformat.ObjectDoc{
				// World pos = (10, 2 + 2*3, 0) = (10, 8, 0), world height = 2 -> half height = 1.
				{ID: "child_box", Mesh: "box", X: 0, Y: 3, PosZ: 0},
			},
		},
		sceneformat.ObjectDoc{
			ID:   "sel_parent",
			Mesh: "box",
			X:    10,
			Y:    6,
			PosZ: 2,
			Children: []sceneformat.ObjectDoc{
				// Directly below sel_parent at world Y=3; must be excluded when dropping sel_parent.
				{ID: "sel_child", Mesh: "box", X: 0, Y: -3, PosZ: 0},
			},
		},
		// Far from floor (X = -80): must fall back to PlaceHeight3D.
		sceneformat.ObjectDoc{ID: "floating", Mesh: "box", X: -80, Y: 10, PosZ: 0},
	)

	// Parented child drop onto floor top (Y=0.5): child has world half-height 1.0 -> world Y = 1.5 -> local Y = (1.5 - 2)/2 = -0.25.
	ed.SelectObject("child_box")
	if err := ed.DropSelectedToGround3D(false); err != nil {
		t.Fatalf("parented DropSelectedToGround3D: %v", err)
	}
	cb, _, _ := ed.FindObject("child_box")
	assertNear32(t, "parented child_box local Y", cb.Y, -0.25, 0.02)

	// Child-of-selected self-exclusion: sel_parent drops onto floor (Y=0.5), NOT onto sel_child (Y=3.5).
	// sel_parent + sel_child combined mesh? Wait: sel_parent's own mesh bottom is at sel_parent.Y - 0.5 -> lands at Y = 1.0.
	ed.SelectObject("sel_parent")
	if err := ed.DropSelectedToGround3D(false); err != nil {
		t.Fatalf("sel_parent DropSelectedToGround3D: %v", err)
	}
	sp, _, _ := ed.FindObject("sel_parent")
	assertNear32(t, "sel_parent dropped past own child onto floor", sp.Y, 1.0, 0.02)

	// PlaceHeight3D fallback when no surface lies below.
	if err := ed.SetPlaceOptions3D(2.5, false, false); err != nil {
		t.Fatalf("SetPlaceOptions3D: %v", err)
	}
	ed.SelectObject("floating")
	if err := ed.DropSelectedToGround3D(false); err != nil {
		t.Fatalf("floating DropSelectedToGround3D: %v", err)
	}
	fl, _, _ := ed.FindObject("floating")
	assertNear32(t, "floating landed on PlaceHeight3D=2.5 (center Y=3.0)", fl.Y, 3.0, 0.02)

	// 2. Transformed terrain drop, downward-only check, hidden terrain exclusion, and cursor-ray surface snap.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "terrain"), 0o755); err != nil {
		t.Fatal(err)
	}
	hm := world3d.NewHeightmap(17, 17, 1, 10)
	for i := range hm.Heights {
		hm.Heights[i] = 0.2 // 0.2 * heightScale(10) = 2.0 in terrain local space
	}
	hmBytes, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terrain", "hill.png"), hmBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	terrYAML := "version: 1\nname: Hill\nsize: [17, 17]\nheightmap: terrain/hill.png\ncellSize: 1\nheightScale: 10\nlayers:\n  - name: grass\n"
	if err := os.WriteFile(filepath.Join(dir, "terrain", "hill.terrain.yaml"), []byte(terrYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	gameYAML := "version: 2\nname: TerrDrop\nid: dev.example.terrdrop\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	// Terrain object translated to (20, 5, 10): world surface sits at Y = 5 + 2 = 7 over X in [20..36], Z in [10..26].
	sceneYAML := "version: 4\nname: Main\nlayers:\n  - name: world\n    objects:\n      - id: hill\n        x: 20\n        y: 5\n        posZ: 10\n        terrain: terrain/hill.terrain.yaml\n      - id: above_hill\n        mesh: box\n        x: 28\n        y: 15\n        posZ: 18\n      - id: below_hill\n        mesh: box\n        x: 24\n        y: 2\n        posZ: 18\n"
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	edT, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := edT.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := edT.OpenTerrainProjectFile("terrain/hill.terrain.yaml"); err != nil {
		t.Fatalf("OpenTerrainProjectFile: %v", err)
	}
	edT.SetViewMode(editor.ViewMode3D)
	if err := edT.SetPlaceOptions3D(-10, false, false); err != nil {
		t.Fatal(err)
	}

	// Object above transformed terrain lands on world surface Y = 7.0 (box center Y = 7.5).
	edT.SelectObject("above_hill")
	if err := edT.DropSelectedToGround3D(false); err != nil {
		t.Fatalf("DropSelectedToGround3D onto transformed terrain: %v", err)
	}
	ah, _, _ := edT.FindObject("above_hill")
	assertNear32(t, "above_hill landed on transformed terrain (Y=7.5)", ah.Y, 7.5, 0.1)

	// Object BELOW transformed terrain must NOT snap upward to terrain; falls back to PlaceHeight3D = -10 (center -9.5).
	edT.SelectObject("below_hill")
	if err := edT.DropSelectedToGround3D(false); err != nil {
		t.Fatalf("below_hill DropSelectedToGround3D: %v", err)
	}
	bh, _, _ := edT.FindObject("below_hill")
	assertNear32(t, "below_hill did not snap up to terrain, fell back to PlaceHeight3D", bh.Y, -9.5, 0.1)

	// Hidden terrain must be ignored by DropSelectedToGround3D (falls back to PlaceHeight3D = -10).
	edT.Undo() // restore below_hill
	edT.Undo() // restore above_hill to Y=15
	edT.SetObjectHidden("hill", true)
	edT.SelectObject("above_hill")
	if err := edT.DropSelectedToGround3D(false); err != nil {
		t.Fatalf("DropSelectedToGround3D with hidden terrain: %v", err)
	}
	ah, _, _ = edT.FindObject("above_hill")
	assertNear32(t, "hidden terrain ignored (fell back to PlaceHeight3D)", ah.Y, -9.5, 0.1)
}

func TestVertexSnapCancelPlaySaveAndOrthoDepthTieBreak(t *testing.T) {
	const w, h float32 = 640, 360
	// 1. CancelVertexSnapDrag3D restores exact transform and leaves History untouched; Play() & SaveTab() cancel mid-drag.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	gameYAML := "version: 2\nname: SnapCancel\nid: dev.example.snapcancel\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	sceneYAML := "version: 4\nname: Main\nlayers:\n  - name: world\n    objects:\n      - id: src\n        mesh: box\n        x: -4\n        y: 0\n        posZ: 0\n      - id: dst\n        mesh: box\n        x: 4\n        y: 0\n        posZ: 0\n"
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SetViewMode(editor.ViewMode3D)
	ed.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        0.3,
		Distance:     20,
		FOV:          float32(math.Pi / 3),
		Near:         0.1,
		Far:          500,
		Orthographic: true,
	}
	ed.SelectObject("src")
	sx0, sy0, _, _ := ed.Camera3D.Project([3]float32{-3.5, -0.5, 0.5}, w, h)
	tx, ty, _, _ := ed.Camera3D.Project([3]float32{3.5, -0.5, 0.5}, w, h)

	// CancelVertexSnapDrag3D restores pre-drag transform and adds no history.
	histBefore := ed.History.Len()
	if !ed.BeginVertexSnapDrag3D(sx0, sy0, w, h) {
		t.Fatal("BeginVertexSnapDrag3D failed")
	}
	ed.UpdateVertexSnapDrag3D(tx, ty)
	ed.CancelVertexSnapDrag3D()
	if ed.VertexSnapDragging3D() {
		t.Fatal("VertexSnapDragging3D still true after cancel")
	}
	src, _, _ := ed.FindObject("src")
	assertNear32(t, "src.X restored after CancelVertexSnapDrag3D", src.X, -4, 1e-4)
	if ed.History.Len() != histBefore {
		t.Fatalf("History polluted after cancel: %d != %d", ed.History.Len(), histBefore)
	}

	// SaveTab mid-vertex-snap-drag cancels and restores before saving.
	if !ed.BeginVertexSnapDrag3D(sx0, sy0, w, h) {
		t.Fatal("BeginVertexSnapDrag3D failed before SaveTab")
	}
	ed.UpdateVertexSnapDrag3D(tx, ty)
	ed.SetVertexSnapHold(true)
	if err := ed.SaveTab(0); err != nil {
		t.Fatalf("SaveTab: %v", err)
	}
	if ed.VertexSnapDragging3D() || ed.VertexSnapHold() {
		t.Fatal("SaveTab did not cancel vertex snap drag and V-hold")
	}
	src, _, _ = ed.FindObject("src")
	assertNear32(t, "src.X restored by SaveTab", src.X, -4, 1e-4)

	// Play() mid-vertex-snap-drag and mid-3D-marquee cancels both and clears V-hold.
	app := start3DViewport(t, ed)
	var playErr error
	app.Post(func() {
		ed.SelectObject("src")
		if !ed.BeginVertexSnapDrag3D(sx0, sy0, w, h) {
			t.Errorf("BeginVertexSnapDrag3D failed before Play")
			return
		}
		ed.UpdateVertexSnapDrag3D(tx, ty)
		ed.SetVertexSnapHold(true)
		playErr = ed.Play()
	})
	app.Settle()
	if playErr != nil {
		t.Fatalf("Play: %v", playErr)
	}
	if ed.VertexSnapDragging3D() || ed.VertexSnapHold() {
		t.Fatal("Play did not cancel vertex snap drag / V-hold")
	}
	app.Post(func() { ed.Stop() })
	app.Settle()
	src, _, _ = ed.FindObject("src")
	assertNear32(t, "src.X restored before Play", src.X, -4, 1e-4)

	app.Post(func() {
		if !ed.BeginMarquee3D(10, 10, w, h) {
			t.Errorf("BeginMarquee3D failed before Play")
			return
		}
		playErr = ed.Play()
	})
	app.Settle()
	if playErr != nil {
		t.Fatalf("Play during marquee: %v", playErr)
	}
	if ed.Marquee3DActive() {
		t.Fatal("Play did not cancel 3D marquee")
	}
	app.Post(func() { ed.Stop() })
	app.Settle()

	// 2. Orthographic Top view depth tie-breaking: two stacked boxes at identical (X, Z) -> nearest to camera (higher Y) wins.
	edTop := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "mover", Mesh: "box", X: -4, Y: 0, PosZ: 0},
		sceneformat.ObjectDoc{ID: "low_target", Mesh: "box", X: 4, Y: 0, PosZ: 0},
		sceneformat.ObjectDoc{ID: "high_target", Mesh: "box", X: 4, Y: 10, PosZ: 0},
	)
	edTop.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        float32(math.Pi / 2), // Top view looking straight down -Y
		Distance:     40,
		FOV:          float32(math.Pi / 3),
		Near:         0.1,
		Far:          500,
		Orthographic: true,
	}
	edTop.SelectObject("mover")
	// Mover top-right corner (-3.5, 0.5, 0.5) projects to same pixel as (-3.5, -0.5, 0.5); top corner (Y=0.5) is nearer.
	msx, msy, _, _ := edTop.Camera3D.Project([3]float32{-3.5, 0.5, 0.5}, w, h)
	// Target corner (3.5, 10.5, 0.5) on high_target projects to identical pixel as (3.5, 0.5, 0.5) on low_target.
	tsx, tsy, _, _ := edTop.Camera3D.Project([3]float32{3.5, 10.5, 0.5}, w, h)
	if !edTop.BeginVertexSnapDrag3D(msx, msy, w, h) {
		t.Fatal("Top-view BeginVertexSnapDrag3D failed")
	}
	edTop.UpdateVertexSnapDrag3D(tsx, tsy)
	srcPt, tgtPt, hasTarget := edTop.VertexSnapPreview3D()
	if !hasTarget {
		t.Fatal("expected hasTarget=true in Top ortho view")
	}
	assertNear32(t, "Top-view nearest source vertex Y (top face, not bottom)", srcPt[1], 0.5, 0.05)
	assertNear32(t, "Top-view nearest target vertex Y (high_target top face, not low_target)", tgtPt[1], 10.5, 0.05)
	edTop.CancelVertexSnapDrag3D()
}

func TestGizmoPivot3DScaleLocalParentChildAndUndo(t *testing.T) {
	const w, h float32 = 640, 360

	// 1. Multi-object Scale in GizmoPivotMedian vs GizmoPivotActive.
	runMultiScale := func(t *testing.T, pivot editor.GizmoPivot3D) (a, b sceneformat.ObjectDoc, ed *editor.Editor) {
		t.Helper()
		ed = newTest3DEditor(t,
			sceneformat.ObjectDoc{ID: "a", X: -20, Depth: 10},
			sceneformat.ObjectDoc{ID: "b", X: 20, Depth: 10},
		)
		ed.Camera3D = editor.OrbitCamera3D{
			Target:       [3]float32{0, 0, 0},
			Yaw:          0,
			Pitch:        float32(math.Pi / 2),
			Distance:     200,
			FOV:          float32(math.Pi / 3),
			Near:         0.5,
			Far:          5000,
			Orthographic: true,
		}
		ed.SelectObjectsWithPrimary([]string{"a", "b"}, "a")
		ed.SetGizmoMode3D(editor.Gizmo3DScale)
		ed.SetGizmoPivot3D(pivot)
		origin := float32(0)
		if pivot == editor.GizmoPivotActive {
			origin = -20
		}
		sx0, sy0, _, _ := ed.Camera3D.Project([3]float32{origin + 20, 0, 0}, w, h)
		sx1, sy1, _, _ := ed.Camera3D.Project([3]float32{origin + 40, 0, 0}, w, h)
		if !ed.BeginGizmoDragAxis3D(editor.Axis3DX, sx0, sy0, w, h) {
			t.Fatalf("pivot %v scale begin failed", pivot)
		}
		ed.UpdateGizmoDrag3D(sx1, sy1)
		if !ed.EndGizmoDrag3D() {
			t.Fatalf("pivot %v scale end failed", pivot)
		}
		oa, _, _ := ed.FindObject("a")
		ob, _, _ := ed.FindObject("b")
		return *oa, *ob, ed
	}

	medA, medB, edMed := runMultiScale(t, editor.GizmoPivotMedian)
	if !(medA.X < -25) || !(medB.X > 25) {
		t.Fatalf("Median scale should push A left and B right from centroid: A.X=%v B.X=%v", medA.X, medB.X)
	}
	if !edMed.Undo() {
		t.Fatal("Median scale Undo failed")
	}
	oa, _, _ := edMed.FindObject("a")
	ob, _, _ := edMed.FindObject("b")
	assertNear32(t, "Median scale Undo A.X", oa.X, -20, 1e-3)
	assertNear32(t, "Median scale Undo B.X", ob.X, 20, 1e-3)
	if !edMed.Redo() {
		t.Fatal("Median scale Redo failed")
	}
	oa, _, _ = edMed.FindObject("a")
	assertNear32(t, "Median scale Redo A.X", oa.X, medA.X, 1e-3)

	actA, actB, _ := runMultiScale(t, editor.GizmoPivotActive)
	assertNear32(t, "Active scale keeps active A.X fixed", actA.X, -20, 1e-3)
	if !(actB.X > 30) {
		t.Fatalf("Active scale should push B outward from A (-20): B.X=%v", actB.X)
	}

	// 2. GizmoPivotIndividual + GizmoSpaceLocal rotates each object around its own local axis.
	edLoc := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "a", X: -20, Y: 0, PosZ: 0, RotY: 0, Depth: 10},
		sceneformat.ObjectDoc{ID: "b", X: 20, Y: 0, PosZ: 0, RotY: float32(math.Pi / 2), Depth: 10},
	)
	edLoc.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          float32(math.Pi / 2), // Looking along -X so YZ plane is screen-facing
		Pitch:        0,
		Distance:     200,
		FOV:          float32(math.Pi / 3),
		Near:         0.5,
		Far:          5000,
		Orthographic: true,
	}
	edLoc.SelectObjectsWithPrimary([]string{"a", "b"}, "a")
	edLoc.SetGizmoMode3D(editor.Gizmo3DRotate)
	edLoc.SetGizmoSpace3D(editor.GizmoSpaceLocal)
	edLoc.SetGizmoPivot3D(editor.GizmoPivotIndividual)
	sx0, sy0, _, _ := edLoc.Camera3D.Project([3]float32{0, 30, 0}, w, h)
	sx1, sy1, _, _ := edLoc.Camera3D.Project([3]float32{0, 0, 30}, w, h)
	if !edLoc.BeginGizmoDragAxis3D(editor.Axis3DX, sx0, sy0, w, h) {
		t.Fatal("Individual+Local BeginGizmoDragAxis3D failed")
	}
	edLoc.UpdateGizmoDrag3D(sx1, sy1)
	if !edLoc.EndGizmoDrag3D() {
		t.Fatal("Individual+Local EndGizmoDrag3D failed")
	}
	la, _, _ := edLoc.FindObject("a")
	lb, _, _ := edLoc.FindObject("b")
	assertNear32(t, "Individual+Local A.X unchanged", la.X, -20, 1e-3)
	assertNear32(t, "Individual+Local B.X unchanged", lb.X, 20, 1e-3)
	// Both A (RotY=0) and B (RotY=pi/2) rotated around their OWN local +X axis -> both have matching RotX change and unchanged RotY!
	assertNear32(t, "Individual+Local A.RotX", la.RotX, float32(math.Pi/2), 0.1)
	assertNear32(t, "Individual+Local B.RotX (own local X)", lb.RotX, float32(math.Pi/2), 0.1)
	assertNear32(t, "Individual+Local B.RotY preserved", lb.RotY, float32(math.Pi/2), 0.1)

	// 3. Selecting both parent and child must not double-transform the child.
	edPC := newTest3DEditor(t,
		sceneformat.ObjectDoc{
			ID: "p", X: 0, Y: 0, PosZ: 0, Depth: 10,
			Children: []sceneformat.ObjectDoc{
				{ID: "c", X: 10, Y: 0, PosZ: 0, Depth: 10},
			},
		},
	)
	edPC.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        float32(math.Pi / 2),
		Distance:     200,
		FOV:          float32(math.Pi / 3),
		Near:         0.5,
		Far:          5000,
		Orthographic: true,
	}
	edPC.SelectObjectsWithPrimary([]string{"p", "c"}, "p")
	edPC.SetGizmoMode3D(editor.Gizmo3DTranslate)
	px0, py0, _, _ := edPC.Camera3D.Project([3]float32{0, 0, 0}, w, h)
	px1, py1, _, _ := edPC.Camera3D.Project([3]float32{15, 0, 0}, w, h)
	if !edPC.BeginGizmoDragAxis3D(editor.Axis3DX, px0, py0, w, h) {
		t.Fatal("parent+child drag begin failed")
	}
	edPC.UpdateGizmoDrag3D(px1, py1)
	if !edPC.EndGizmoDrag3D() {
		t.Fatal("parent+child drag end failed")
	}
	pObj, _, _ := edPC.FindObject("p")
	cObj, _, _ := edPC.FindObject("c")
	assertNear32(t, "parent moved +15", pObj.X, 15, 0.5)
	assertNear32(t, "child local X unchanged (no double-transform)", cObj.X, 10, 1e-3)
}

func TestMarquee3DParentHierarchyQuadPaneNearStraddleAndAltTouch(t *testing.T) {
	const w, h float32 = 640, 360

	// 1. Rotated & scaled parent hierarchy: child at local (10,0,0) under parent RotY=90deg, Scale=2 -> world (0,0,-20).
	ed := newTest3DEditor(t,
		sceneformat.ObjectDoc{
			ID:     "root",
			X:      0,
			Y:      0,
			PosZ:   0,
			RotY:   float32(math.Pi / 2),
			ScaleX: sceneformat.Float32(2),
			ScaleY: sceneformat.Float32(2),
			ScaleZ: sceneformat.Float32(2),
			Depth:  4,
			Children: []sceneformat.ObjectDoc{
				{ID: "nested", Mesh: "box", X: 10, Y: 0, PosZ: 0},
			},
		},
	)
	ed.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        float32(math.Pi / 2), // Top view
		Distance:     100,
		FOV:          float32(math.Pi / 3),
		Near:         0.5,
		Far:          1000,
		Orthographic: true,
	}
	// Nested child world pos is (0, 0, -20), NOT (10, 0, 0).
	nx, ny, _, vis := ed.Camera3D.Project([3]float32{0, 0, -20}, w, h)
	if !vis {
		t.Fatal("nested child not visible")
	}
	hits := ed.SelectMarquee3D(nx-25, ny-25, nx+25, ny+25, w, h, false, false, editor.MarqueeEnclose)
	if !slices.Equal(hits, []string{"nested"}) {
		t.Fatalf("rotated/scaled hierarchy marquee selected %v, want [nested]", hits)
	}

	// 2. Non-primary quad-view pane selection (pane 1 = Top ortho).
	ed.SetViewport3DLayout(editor.Viewport3DLayoutQuad)
	if !ed.SetActiveViewport3DPane(1) {
		t.Fatal("SetActiveViewport3DPane(1) failed")
	}
	p1Cam := ed.Viewport3DPaneCamera(1)
	px, py, _, vis := p1Cam.Project([3]float32{0, 0, -20}, w, h)
	if !vis {
		t.Fatal("nested child not visible in pane 1")
	}
	ed.ClearSelection()
	p1Hits := ed.SelectMarquee3D(px-25, py-25, px+25, py+25, w, h, false, false, editor.MarqueeTouch)
	if !slices.Contains(p1Hits, "nested") {
		t.Fatalf("pane 1 marquee hits = %v, want to contain nested", p1Hits)
	}

	// 3. Near-plane straddling OBB: huge box spanning camera's near plane with all 8 corners outside a tiny central rect.
	edNear := newTest3DEditor(t,
		sceneformat.ObjectDoc{
			ID:     "straddler",
			Mesh:   "box",
			X:      0,
			Y:      0,
			PosZ:   10, // camera eye at Z=20 looking toward -Z; box spans Z in [-20, +40], straddling eye & near plane!
			ScaleX: sceneformat.Float32(60),
			ScaleY: sceneformat.Float32(60),
			ScaleZ: sceneformat.Float32(60),
		},
	)
	edNear.Camera3D = editor.OrbitCamera3D{
		Target:   [3]float32{0, 0, 0},
		Yaw:      0,
		Pitch:    0,
		Distance: 20,
		FOV:      float32(math.Pi / 3),
		Near:     0.5,
		Far:      500,
	}
	nearHits := edNear.SelectMarquee3D(w/2-5, h/2-5, w/2+5, h/2+5, w, h, false, false, editor.MarqueeTouch)
	if !slices.Equal(nearHits, []string{"straddler"}) {
		t.Fatalf("near-plane straddling box marquee touch = %v, want [straddler]", nearHits)
	}

	// 4. Alt touch-marquee stays MarqueeTouch even when dragging left-to-right (sx > startX).
	edAlt := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "center_box", X: 0, Y: 0, PosZ: 0, Depth: 16},
	)
	edAlt.Camera3D = editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        0,
		Distance:     200,
		FOV:          float32(math.Pi / 3),
		Near:         0.5,
		Far:          500,
		Orthographic: true,
	}
	cx, cy, _, _ := edAlt.Camera3D.Project([3]float32{0, 0, 0}, w, h)
	if !edAlt.BeginMarquee3DWith(cx-4, cy-4, w, h, false, false, editor.MarqueeTouch) {
		t.Fatal("BeginMarquee3DWith(MarqueeTouch) failed")
	}
	// Drag left-to-right (+8 px) via UpdateViewport3DDrag: must preserve MarqueeTouch!
	edAlt.UpdateViewport3DDrag(cx+4, cy+4)
	r, ok := edAlt.Marquee3DRect()
	if !ok || r.Mode != editor.MarqueeTouch {
		t.Fatalf("Alt left-to-right drag mode = (%v, %v), want MarqueeTouch", r.Mode, ok)
	}
	gotAlt := edAlt.EndMarquee3D()
	if !slices.Equal(gotAlt, []string{"center_box"}) {
		t.Fatalf("Alt left-to-right touch marquee selected %v, want [center_box]", gotAlt)
	}
}

func TestMultiPaneViewStateTabSwitchingOpenProjectDemoAndSettings(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	gameYAML := "version: 2\nname: MultiPaneState\nid: dev.example.multipanestate\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n    - name: second\n      path: scenes/second.scene.yaml\n"
	sceneA := "version: 4\nname: Main\nlayers:\n  - name: world\n    objects:\n      - id: a\n        mesh: box\n"
	sceneB := "version: 4\nname: Second\nlayers:\n  - name: world\n    objects:\n      - id: b\n        mesh: sphere\n"
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), []byte(sceneA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "second.scene.yaml"), []byte(sceneB), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	ed.SetViewMode(editor.ViewMode3D)
	perspCamA := editor.OrbitCamera3D{Target: [3]float32{3, 4, 5}, Yaw: 0.7, Pitch: 0.35, Distance: 42, FOV: 1.0, Near: 0.5, Far: 2000}
	ed.Camera3D = perspCamA
	if !ed.SaveCameraBookmark3D(1) {
		t.Fatal("SaveCameraBookmark3D(1) failed")
	}

	// Switch to Quad view and activate pane 2 (Front ortho); SaveViewState must STILL persist pane 0's perspCamA!
	ed.SetViewport3DLayout(editor.Viewport3DLayoutQuad)
	if !ed.SetActiveViewport3DPane(2) {
		t.Fatal("SetActiveViewport3DPane(2) failed")
	}
	ed.OrbitViewport3DPane(2, 0.2, 0.1)
	pane2CamA := ed.Camera3D
	if err := ed.SaveViewState(); err != nil {
		t.Fatalf("SaveViewState: %v", err)
	}

	// Open second scene in a new tab: must NOT leak scene A's bookmarks or pane 2 camera.
	if err := ed.OpenProjectFile("scenes/second.scene.yaml"); err != nil {
		t.Fatalf("OpenProjectFile(second): %v", err)
	}
	if _, ok := ed.CameraBookmark3D(1); ok {
		t.Fatal("scene A bookmark leaked into scene B tab")
	}
	perspCamB := editor.OrbitCamera3D{Target: [3]float32{-9, 1, 2}, Yaw: -0.4, Pitch: 0.2, Distance: 88, FOV: 1.0, Near: 0.5, Far: 2000}
	ed.SetActiveViewport3DPane(0)
	ed.Camera3D = perspCamB

	// Switch back to tab 0 (main): pane 2 active and both pane 0 and pane 2 cameras + bookmark 1 restored cleanly!
	if err := ed.SelectTab(0); err != nil {
		t.Fatalf("SelectTab(0): %v", err)
	}
	if ed.ActiveViewport3DPane() != 2 {
		t.Fatalf("tab 0 active pane = %d, want 2", ed.ActiveViewport3DPane())
	}
	if ed.Camera3D != pane2CamA {
		t.Fatalf("tab 0 pane 2 camera = %+v, want %+v", ed.Camera3D, pane2CamA)
	}
	if ed.Viewport3DPaneCamera(0) != perspCamA {
		t.Fatalf("tab 0 pane 0 camera = %+v, want %+v", ed.Viewport3DPaneCamera(0), perspCamA)
	}
	if _, ok := ed.CameraBookmark3D(1); !ok {
		t.Fatal("tab 0 bookmark 1 missing after tab switch")
	}

	// Reopening project in fresh Editor restores perspCamA (NOT pane 2's ortho camera!).
	edReopen, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := edReopen.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject reopen: %v", err)
	}
	if edReopen.Camera3D != perspCamA {
		t.Fatalf("reopened scene camera = %+v, want pane 0 perspCamA %+v", edReopen.Camera3D, perspCamA)
	}

	// OpenDemo clears bookmarks and resets active pane to 0.
	if err := ed.OpenDemo(); err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	if ed.ActiveViewport3DPane() != 0 {
		t.Fatalf("OpenDemo active pane = %d, want 0", ed.ActiveViewport3DPane())
	}
	if len(ed.CameraBookmarks3D()) != 0 {
		t.Fatalf("OpenDemo leaked bookmarks: %+v", ed.CameraBookmarks3D())
	}

	// OpenProject on a different project with no viewstate clears bookmarks & resets panes.
	ed.Camera3D = perspCamA
	ed.SaveCameraBookmark3D(2)
	ed.SetViewport3DLayout(editor.Viewport3DLayoutQuad)
	ed.SetActiveViewport3DPane(3)
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "game.yaml"), []byte("version: 2\nname: EmptyProj\nid: dev.example.empty\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir2); err != nil {
		t.Fatalf("OpenProject(dir2): %v", err)
	}
	if ed.ActiveViewport3DPane() != 0 || len(ed.CameraBookmarks3D()) != 0 {
		t.Fatalf("OpenProject(dir2) leaked pane=%d bookmarks=%v", ed.ActiveViewport3DPane(), ed.CameraBookmarks3D())
	}

	// ±Inf camera bookmark values are refused.
	ed.Camera3D.Yaw = float32(math.Inf(1))
	if ed.SaveCameraBookmark3D(1) {
		t.Fatal("SaveCameraBookmark3D accepted +Inf yaw")
	}
	ed.Camera3D.Yaw = float32(math.Inf(-1))
	if ed.SaveCameraBookmark3D(1) {
		t.Fatal("SaveCameraBookmark3D accepted -Inf yaw")
	}

	// EditorSettings snap.vertex YAML round-trip.
	s := editor.DefaultEditorSettings()
	s.Snap = &editor.SnapSettings{Vertex: true}
	encoded, err := editor.EncodeEditorSettings(&s)
	if err != nil {
		t.Fatalf("EncodeEditorSettings: %v", err)
	}
	parsed, err := editor.ParseEditorSettings(encoded)
	if err != nil {
		t.Fatalf("ParseEditorSettings: %v", err)
	}
	if parsed.Snap == nil || !parsed.Snap.Vertex {
		t.Fatalf("EditorSettings snap.vertex did not round-trip: %+v", parsed.Snap)
	}
}

// A press on a Split or Quad pane routes like a press on the single viewport: with Space held it navigates and edits nothing, and with a GridMap tool a press no pointer stroke drew (such as an accessibility action) paints one cell instead of selecting.
func TestMultiPanePressRoutesLikeSingleViewport(t *testing.T) {
	t.Run("space held", func(t *testing.T) {
		ed := newTest3DEditor(t, sceneformat.ObjectDoc{ID: "cube", Mesh: "box", ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(2)})
		// The cube sits low in pane 0, clear of the toolbar and legend overlays that cover the top of the viewport frame.
		ed.Camera3D = editor.OrbitCamera3D{Target: [3]float32{0, 6, 0}, Pitch: 0.3, Distance: 20, FOV: float32(math.Pi / 3), Near: 0.5, Far: 1000}
		ed.SetViewport3DLayout(editor.Viewport3DLayoutQuad)
		app := start3DViewport(t, ed)
		ed.ClearSelection()
		cw, ch := ed.CanvasSize()
		sx, sy, _, vis := ed.Camera3D.Project([3]float32{0, 0, 0}, cw, ch)
		if !vis || !(sy >= ch*0.7) || !(sy <= ch*0.9) {
			t.Fatalf("cube origin projects to (%v, %v) visible %v in a %vx%v pane, want its lower part", sx, sy, vis, cw, ch)
		}
		app.KeyDown("space")
		app.PressAt("id:editor-viewport-pane-0", pt(sx, sy))
		app.KeyUp("space")
		if ed.SelectedID != "" {
			t.Fatalf("a pane press with Space held selected %q, want nothing", ed.SelectedID)
		}
		app.PressAt("id:editor-viewport-pane-0", pt(sx, sy))
		if ed.SelectedID != "cube" {
			t.Fatalf("a pane press without Space selected %q, want cube", ed.SelectedID)
		}
	})
	t.Run("gridmap tool", func(t *testing.T) {
		_, ed := setupGridMapProject(t)
		ed.Camera3D = editor.OrbitCamera3D{Target: [3]float32{2, 0, 2}, Pitch: 1.2, Distance: 20, FOV: float32(math.Pi / 3), Near: 0.5, Far: 1000}
		ed.SetViewport3DLayout(editor.Viewport3DLayoutQuad)
		// The GridMap palette narrows the viewport, so a larger window leaves pane 0 room below the toolbar and legend overlays.
		app := start3DViewport(t, ed, nsgotest.Size(1600, 1000))
		cw, ch := ed.CanvasSize()
		app.PressAt("id:editor-viewport-pane-0", pt(cw/2, ch*0.85))
		if got := ed.GridMap().Count(); got != 1 {
			t.Fatalf("a pane press with the Paint tool left %d cells, want 1", got)
		}
		if ed.SelectedID != "keep_grid" {
			t.Fatalf("a pane press with the Paint tool changed the selection to %q, want keep_grid", ed.SelectedID)
		}
	})
}
