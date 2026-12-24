package editor_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func newPath2DEditor(t *testing.T, objs ...sceneformat.ObjectDoc) *editor.Editor {
	t.Helper()
	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		Name:            "Path2DPivot",
		VirtualWidth:    320,
		VirtualHeight:   180,
		BackgroundColor: "#141824",
		Layers: []sceneformat.LayerDoc{{
			Name:    "actors",
			Space:   sceneformat.SpaceWorld,
			Objects: objs,
		}},
	}
	ed, err := editor.New(doc, testResolver())
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetCanvasSize(640, 360)
	ed.SetView2D(editor.View2D{X: 160, Y: 90, Zoom: 1})
	return ed
}

func getPath2DPoints(t *testing.T, ed *editor.Editor, objectID, comp, field string) []sceneformat.PathPoint2D {
	t.Helper()
	raw, ok := ed.ComponentField(objectID, comp, field)
	if !ok {
		t.Fatalf("%s.%s.%s missing", objectID, comp, field)
	}
	pts, err := sceneformat.ParseBezierPoints(raw)
	if err != nil {
		t.Fatalf("ParseBezierPoints(%s.%s.%s): %v", objectID, comp, field, err)
	}
	return pts
}

func evalBezierPathLocal(pts []sceneformat.PathPoint2D, closed bool, seg int, u float64) (float64, float64) {
	a := pts[seg]
	b := pts[(seg+1)%len(pts)]
	p0x, p0y := a.X, a.Y
	p1x, p1y := a.X+a.OutX, a.Y+a.OutY
	p2x, p2y := b.X+b.InX, b.Y+b.InY
	p3x, p3y := b.X, b.Y
	om := 1 - u
	om2 := om * om
	om3 := om2 * om
	u2 := u * u
	u3 := u2 * u
	x := om3*p0x + 3*om2*u*p1x + 3*om*u2*p2x + u3*p3x
	y := om3*p0y + 3*om2*u*p1y + 3*om*u2*p2y + u3*p3y
	return x, y
}

func spriteWorldCorners(t *testing.T, ed *editor.Editor, objectID string) [4]math2d.Vec2 {
	t.Helper()
	scene := ed.ActiveScene()
	if scene == nil {
		t.Fatal("ActiveScene is nil")
	}
	bo := scene.Object(objectID)
	if bo == nil || bo.Doc == nil || bo.Sprite == nil {
		t.Fatalf("built sprite %q missing", objectID)
	}
	rx := -bo.Doc.OriginX
	ry := -bo.Doc.OriginY
	rw := bo.Sprite.Frame.Width
	rh := bo.Sprite.Frame.Height
	return [4]math2d.Vec2{
		bo.World.TransformPoint(math2d.Vec2{X: rx, Y: ry}),
		bo.World.TransformPoint(math2d.Vec2{X: rx + rw, Y: ry}),
		bo.World.TransformPoint(math2d.Vec2{X: rx + rw, Y: ry + rh}),
		bo.World.TransformPoint(math2d.Vec2{X: rx, Y: ry + rh}),
	}
}

func TestPath2DBezierHandlesRenderingHitTestAndParentedTransform(t *testing.T) {
	sx, sy := float32(2), float32(-1.5)
	ed := newPath2DEditor(t, sceneformat.ObjectDoc{
		ID:       "rail_parent",
		X:        100,
		Y:        60,
		Rotation: float32(math.Pi / 2),
		ScaleX:   &sx,
		ScaleY:   &sy,
		Children: []sceneformat.ObjectDoc{{
			ID: "rail",
			X:  10,
			Y:  -5,
			Components: map[string]any{
				"path2d": map[string]any{
					"version": 1,
					"closed":  true,
					"points": []sceneformat.PathPoint2D{
						{X: 0, Y: 0, InX: -15, InY: 10, OutX: 25, OutY: -15},
						{X: 80, Y: 20, InX: -20, InY: -25, OutX: 20, OutY: 25},
						{X: 40, Y: 70, InX: 20, InY: 10, OutX: -20, OutY: -10},
					},
				},
			},
		}},
	})
	ed.SelectObject("rail")

	shapes := ed.VisibleShapes2D()
	var pathShape *editor.DrawnShape2D
	for i := range shapes {
		if shapes[i].ObjectID == "rail" && shapes[i].Component == "path2d" && shapes[i].Field == "points" {
			pathShape = &shapes[i]
			break
		}
	}
	if pathShape == nil {
		t.Fatalf("path2d.points missing from VisibleShapes2D: %+v", shapes)
	}
	if pathShape.Kind != sceneformat.FieldBezierPoints || !pathShape.Selected {
		t.Fatalf("unexpected pathShape metadata: %+v", pathShape)
	}
	// Closed 3-point curve tessellates 3 segments * 24 + 1 = 73 canvas points and closes back to start.
	if len(pathShape.Points) != 73 {
		t.Fatalf("tessellated closed path points = %d, want 73", len(pathShape.Points))
	}
	first, last := pathShape.Points[0], pathShape.Points[len(pathShape.Points)-1]
	if !near(first.X, last.X, 1e-3) || !near(first.Y, last.Y, 1e-3) {
		t.Fatalf("closed curve endpoints do not meet: first=%+v last=%+v", first, last)
	}

	handles := ed.ShapeHandles2D()
	a0 := findHandle(t, handles, "path2d", "points", editor.ShapeHandleBezierAnchor, 0)
	in0 := findHandle(t, handles, "path2d", "points", editor.ShapeHandleBezierIn, 0)
	out0 := findHandle(t, handles, "path2d", "points", editor.ShapeHandleBezierOut, 0)
	ins2 := findHandle(t, handles, "path2d", "points", editor.ShapeHandleBezierInsert, 2)

	// Verify PickShapeHandle2D resolves anchor, tangent handles, and closing-segment curve insert cleanly.
	if h, ok := ed.PickShapeHandle2D(a0.Pos.X, a0.Pos.Y); !ok || h.Kind != editor.ShapeHandleBezierAnchor || h.Index != 0 {
		t.Fatalf("PickShapeHandle2D(anchor 0) = (%+v, %v), want BezierAnchor 0", h, ok)
	}
	if h, ok := ed.PickShapeHandle2D(in0.Pos.X, in0.Pos.Y); !ok || h.Kind != editor.ShapeHandleBezierIn || h.Index != 0 {
		t.Fatalf("PickShapeHandle2D(in 0) = (%+v, %v), want BezierIn 0", h, ok)
	}
	if h, ok := ed.PickShapeHandle2D(out0.Pos.X, out0.Pos.Y); !ok || h.Kind != editor.ShapeHandleBezierOut || h.Index != 0 {
		t.Fatalf("PickShapeHandle2D(out 0) = (%+v, %v), want BezierOut 0", h, ok)
	}
	if h, ok := ed.PickShapeHandle2D(ins2.Pos.X, ins2.Pos.Y); !ok || h.Kind != editor.ShapeHandleBezierInsert || h.Index != 2 {
		t.Fatalf("PickShapeHandle2D(closing segment mid) = (%+v, %v), want BezierInsert seg 2", h, ok)
	}

	// Render pass smoke check (must not panic and must draw curve + diamond/circle handles).
	var drawing core.Drawing
	ed.DrawViewport(&drawing, core.Size{Width: 640, Height: 360})
}

func TestPath2DAnchorDragSnapAndSingleUndoRedo(t *testing.T) {
	ed := newPath2DEditor(t, sceneformat.ObjectDoc{
		ID: "track",
		X:  40,
		Y:  30,
		Components: map[string]any{
			"path2d": map[string]any{
				"version": 1,
				"closed":  false,
				"points": []sceneformat.PathPoint2D{
					{X: 0, Y: 0, InX: -10, InY: 5, OutX: 20, OutY: -10},
					{X: 100, Y: 0, InX: -20, InY: -10, OutX: 15, OutY: 5},
				},
			},
		},
	})
	ed.SelectObject("track")
	ed.SetSnapToGrid(true)
	ed.SetGridSize(10)

	before := saveYAML(t, ed)
	a1 := findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierAnchor, 1)
	h, ok := ed.BeginShapeDrag2D(a1.Pos.X, a1.Pos.Y)
	if !ok || h.Kind != editor.ShapeHandleBezierAnchor || h.Index != 1 {
		t.Fatalf("BeginShapeDrag2D = (%+v, %v), want BezierAnchor 1", h, ok)
	}
	// Drag by (+13, +27) -> snapped to (+10, +30) => (110, 30), preserving relative in/out tangents.
	ed.UpdateShapeDrag2D(a1.Pos.X+13, a1.Pos.Y+27)
	if !ed.EndShapeDrag2D() {
		t.Fatal("EndShapeDrag2D returned false")
	}

	if ed.History.Len() != 1 {
		t.Fatalf("History.Len() = %d, want 1", ed.History.Len())
	}
	pts := getPath2DPoints(t, ed, "track", "path2d", "points")
	if !near(float32(pts[1].X), 110, 1e-4) || !near(float32(pts[1].Y), 30, 1e-4) {
		t.Fatalf("anchor 1 after snapped drag = (%v, %v), want (110, 30)", pts[1].X, pts[1].Y)
	}
	if !near(float32(pts[1].InX), -20, 1e-4) || !near(float32(pts[1].InY), -10, 1e-4) ||
		!near(float32(pts[1].OutX), 15, 1e-4) || !near(float32(pts[1].OutY), 5, 1e-4) {
		t.Fatalf("relative tangents mutated on anchor drag: %+v", pts[1])
	}

	after := saveYAML(t, ed)
	ed.Undo()
	if got := saveYAML(t, ed); !bytes.Equal(got, before) {
		t.Fatalf("Undo did not restore pre-drag YAML")
	}
	ed.Redo()
	if got := saveYAML(t, ed); !bytes.Equal(got, after) {
		t.Fatalf("Redo did not restore post-drag YAML")
	}
}

func TestPath2DMirroredVsAltBrokenTangentDrag(t *testing.T) {
	ed := newPath2DEditor(t, sceneformat.ObjectDoc{
		ID: "spline",
		X:  80,
		Y:  80,
		Components: map[string]any{
			"path2d": map[string]any{
				"version": 1,
				"closed":  false,
				"points": []sceneformat.PathPoint2D{
					{X: 0, Y: 0, OutX: 20, OutY: 0},
					{X: 80, Y: 0, InX: -20, InY: -10, OutX: 20, OutY: 10},
					{X: 160, Y: 0, InX: -20, InY: 0},
				},
			},
		},
	})
	ed.SelectObject("spline")

	// 1. Default drag of Out handle on knot 1 mirrors In handle across the anchor.
	out1 := findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierOut, 1)
	if h, ok := ed.BeginShapeDrag2D(out1.Pos.X, out1.Pos.Y); !ok || h.Kind != editor.ShapeHandleBezierOut {
		t.Fatalf("BeginShapeDrag2D(out1) = (%+v, %v)", h, ok)
	}
	ed.UpdateShapeDrag2DWith(out1.Pos.X+15, out1.Pos.Y-25, false)
	if !ed.EndShapeDrag2D() {
		t.Fatal("EndShapeDrag2D mirrored tangent returned false")
	}
	pts := getPath2DPoints(t, ed, "spline", "path2d", "points")
	// Out went from (20, 10) + (15, -25) = (35, -15), so mirrored In must be (-35, 15).
	if !near(float32(pts[1].OutX), 35, 1e-3) || !near(float32(pts[1].OutY), -15, 1e-3) ||
		!near(float32(pts[1].InX), -35, 1e-3) || !near(float32(pts[1].InY), 15, 1e-3) {
		t.Fatalf("mirrored tangent knot 1 = %+v, want Out=(35,-15) In=(-35,15)", pts[1])
	}

	// 2. Alt-drag (breakTangent=true) of In handle on knot 1 leaves Out unchanged!
	in1 := findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierIn, 1)
	if h, ok := ed.BeginShapeDrag2D(in1.Pos.X, in1.Pos.Y); !ok || h.Kind != editor.ShapeHandleBezierIn {
		t.Fatalf("BeginShapeDrag2D(in1) = (%+v, %v)", h, ok)
	}
	ed.UpdateShapeDrag2DWith(in1.Pos.X-10, in1.Pos.Y-20, true)
	if !ed.EndShapeDrag2D() {
		t.Fatal("EndShapeDrag2D broken tangent returned false")
	}
	pts = getPath2DPoints(t, ed, "spline", "path2d", "points")
	if !near(float32(pts[1].InX), -45, 1e-3) || !near(float32(pts[1].InY), -5, 1e-3) {
		t.Fatalf("broken In handle = (%v, %v), want (-45, -5)", pts[1].InX, pts[1].InY)
	}
	if !near(float32(pts[1].OutX), 35, 1e-3) || !near(float32(pts[1].OutY), -15, 1e-3) {
		t.Fatalf("Alt-drag mutated opposite Out handle = (%v, %v), want (35, -15)", pts[1].OutX, pts[1].OutY)
	}

	// 3. CancelShapeDrag2D restores exact pre-drag tangents without adding History.
	histLen := ed.History.Len()
	out1 = findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierOut, 1)
	if _, ok := ed.BeginShapeDrag2D(out1.Pos.X, out1.Pos.Y); !ok {
		t.Fatal("BeginShapeDrag2D for cancel failed")
	}
	ed.UpdateShapeDrag2DWith(out1.Pos.X+50, out1.Pos.Y+40, false)
	if !ed.CancelShapeDrag2D() {
		t.Fatal("CancelShapeDrag2D returned false")
	}
	if ed.History.Len() != histLen {
		t.Fatalf("CancelShapeDrag2D added history step: got %d, want %d", ed.History.Len(), histLen)
	}
	pts = getPath2DPoints(t, ed, "spline", "path2d", "points")
	if !near(float32(pts[1].OutX), 35, 1e-3) || !near(float32(pts[1].InX), -45, 1e-3) {
		t.Fatalf("CancelShapeDrag2D did not restore knot 1: %+v", pts[1])
	}
}

func TestPath2DDeCasteljauCurveInsertionGeometricInvarianceDeleteAndClosedToggle(t *testing.T) {
	origPts := []sceneformat.PathPoint2D{
		{X: 0, Y: 0, InX: -12, InY: 18, OutX: 40, OutY: -65},
		{X: 120, Y: 30, InX: -35, InY: 55, OutX: 30, OutY: -20},
	}
	ed := newPath2DEditor(t, sceneformat.ObjectDoc{
		ID: "curve",
		X:  50,
		Y:  60,
		Components: map[string]any{
			"path2d": map[string]any{
				"version": 1,
				"closed":  false,
				"points":  origPts,
			},
		},
	})
	ed.SelectObject("curve")

	// Sample 20 points along the original cubic segment before insertion.
	const samples = 20
	const splitT = 0.35
	beforeSamples := make([][2]float64, samples)
	for i := range samples {
		u := float64(i) / float64(samples-1)
		x, y := evalBezierPathLocal(origPts, false, 0, u)
		beforeSamples[i] = [2]float64{x, y}
	}

	// Click directly on the curve at t = 0.35 in canvas space!
	targetLocalX, targetLocalY := evalBezierPathLocal(origPts, false, 0, splitT)
	cx, cy := ed.WorldToCanvas(50+float32(targetLocalX), 60+float32(targetLocalY))
	picked, ok := ed.PickShapeHandle2D(cx, cy)
	if !ok || picked.Kind != editor.ShapeHandleBezierInsert || picked.Index != 0 {
		t.Fatalf("PickShapeHandle2D on curve at t=%.2f = (%+v, %v), want BezierInsert seg 0", splitT, picked, ok)
	}
	if !(math.Abs(picked.Param-splitT) <= 0.02) {
		t.Fatalf("picked Param = %v, want ~%v", picked.Param, splitT)
	}

	beforeYAML := saveYAML(t, ed)
	ed.HandleCanvasPress(cx, cy)

	if ed.History.Len() != 1 {
		t.Fatalf("History.Len() after curve click insert = %d, want 1", ed.History.Len())
	}
	afterPts := getPath2DPoints(t, ed, "curve", "path2d", "points")
	if len(afterPts) != 3 {
		t.Fatalf("len(points) after insert = %d, want 3", len(afterPts))
	}

	// Verify exact geometric invariance across all 20 original sample points using picked.Param!
	tSplit := picked.Param
	for i := range samples {
		u := float64(i) / float64(samples-1)
		var gx, gy float64
		if u <= tSplit {
			gx, gy = evalBezierPathLocal(afterPts, false, 0, u/tSplit)
		} else {
			gx, gy = evalBezierPathLocal(afterPts, false, 1, (u-tSplit)/(1-tSplit))
		}
		errDist := math.Hypot(gx-beforeSamples[i][0], gy-beforeSamples[i][1])
		if !(errDist <= 1e-4) {
			t.Fatalf("sample %d (u=%.3f) deviated by %g (> 1e-4): got=(%v,%v) want=(%v,%v)",
				i, u, errDist, gx, gy, beforeSamples[i][0], beforeSamples[i][1])
		}
	}

	// Verify the newly inserted knot (index 1) is selected and CmdDelete deletes the knot (not the object!).
	objID, comp, field, idx, hasSel := ed.SelectedBezierPoint2D()
	if !hasSel || objID != "curve" || comp != "path2d" || field != "points" || idx != 1 {
		t.Fatalf("SelectedBezierPoint2D after insert = (%q,%q,%q,%d,%v), want curve/path2d/points/1", objID, comp, field, idx, hasSel)
	}
	if err := ed.ExecuteCommand(editor.CmdDelete); err != nil {
		t.Fatalf("CmdDelete on selected Bezier knot: %v", err)
	}
	if o, _, _ := ed.FindObject("curve"); o == nil {
		t.Fatal("CmdDelete deleted the entire object instead of the selected Bezier knot")
	}
	if pts := getPath2DPoints(t, ed, "curve", "path2d", "points"); len(pts) != 2 {
		t.Fatalf("len(points) after CmdDelete knot = %d, want 2", len(pts))
	}
	// Attempting to delete below minimum 2 points must fail cleanly.
	if err := ed.RemoveBezierPoint("curve", "path2d", "points", 0); err == nil {
		t.Fatal("RemoveBezierPoint below minimum 2 points should fail")
	}

	// Undo back to 3 points, Undo back to original 2 points (byte-identical YAML).
	ed.Undo()
	if pts := getPath2DPoints(t, ed, "curve", "path2d", "points"); len(pts) != 3 {
		t.Fatalf("after first Undo len(points) = %d, want 3", len(pts))
	}
	ed.Undo()
	if got := saveYAML(t, ed); !bytes.Equal(got, beforeYAML) {
		t.Fatal("after second Undo YAML did not match original before insertion")
	}

	// Closed-loop toggle via CmdTogglePath2DClosed is undoable and subdivides the closing segment cleanly too.
	if err := ed.ExecuteCommand(editor.CmdTogglePath2DClosed); err != nil {
		t.Fatalf("CmdTogglePath2DClosed: %v", err)
	}
	rawClosed, _ := ed.ComponentField("curve", "path2d", "closed")
	if c, _ := rawClosed.(bool); !c {
		t.Fatalf("closed after CmdTogglePath2DClosed = %v, want true", rawClosed)
	}
	if err := ed.InsertBezierPoint("curve", "path2d", "points", 1, 0.5); err != nil {
		t.Fatalf("InsertBezierPoint on closing segment 1: %v", err)
	}
	closedPts := getPath2DPoints(t, ed, "curve", "path2d", "points")
	if len(closedPts) != 3 {
		t.Fatalf("len(points) after closing-segment split = %d, want 3", len(closedPts))
	}
	// Check closing segment midpoint invariance.
	wantMidX, wantMidY := evalBezierPathLocal(origPts, true, 1, 0.5)
	if !(math.Hypot(closedPts[2].X-wantMidX, closedPts[2].Y-wantMidY) <= 1e-4) {
		t.Fatalf("closing split point = (%v,%v), want (%v,%v)", closedPts[2].X, closedPts[2].Y, wantMidX, wantMidY)
	}
	ed.Undo() // undo closing split
	ed.Undo() // undo closed toggle
	rawClosed, _ = ed.ComponentField("curve", "path2d", "closed")
	if c, _ := rawClosed.(bool); c {
		t.Fatalf("closed after Undo = %v, want false", rawClosed)
	}
}

func TestPivot2DHandleDragStationaryCornersAcrossRotationNegativeScaleParentAndScreenSpace(t *testing.T) {
	parentSX, parentSY := float32(1.5), float32(1.5)
	childSX, childSY := float32(-2), float32(3)
	ed := newPath2DEditor(t, sceneformat.ObjectDoc{
		ID:       "rig",
		X:        120,
		Y:        80,
		Rotation: 0.4,
		ScaleX:   &parentSX,
		ScaleY:   &parentSY,
		Children: []sceneformat.ObjectDoc{{
			ID:       "hero",
			X:        20,
			Y:        -15,
			Rotation: 0.65,
			ScaleX:   &childSX,
			ScaleY:   &childSY,
			OriginX:  8,
			OriginY:  8,
			Sprite:   &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
		}},
	})
	ed.SelectObject("hero")

	// Toggle 2D Pivot Edit Mode via command.
	if err := ed.ExecuteCommand(editor.CmdTogglePivotMode2D); err != nil {
		t.Fatalf("CmdTogglePivotMode2D: %v", err)
	}
	if !ed.PivotEditMode2D() {
		t.Fatal("PivotEditMode2D() = false after CmdTogglePivotMode2D")
	}

	beforeCorners := spriteWorldCorners(t, ed, "hero")
	beforeYAML := saveYAML(t, ed)

	// Locate hero's current pivot on canvas.
	scene := ed.ActiveScene()
	bo := scene.Object("hero")
	wOrigin := bo.World.TransformPoint(math2d.Vec2{})
	ox, oy := ed.WorldToCanvas(wOrigin.X, wOrigin.Y)

	if h := ed.PickGizmo2D(ox, oy); h != editor.Handle2DPivot {
		t.Fatalf("PickGizmo2D(origin) in PivotEditMode2D = %v, want Handle2DPivot", h)
	}
	if h := ed.BeginDrag2D(ox, oy); h != editor.Handle2DPivot {
		t.Fatalf("BeginDrag2D(origin) = %v, want Handle2DPivot", h)
	}

	// Drag pivot crosshair on canvas by (+24, -18) pts.
	ed.UpdateDrag2D(ox+24, oy-18, false)
	if !ed.EndDrag2D() {
		t.Fatal("EndDrag2D for Handle2DPivot returned false")
	}

	// Verify OriginX/OriginY changed, 4 world sprite corners stayed visually stationary (< 1e-3), and 1 History step recorded!
	hero, _, _ := ed.FindObject("hero")
	if near(hero.OriginX, 8, 1e-2) && near(hero.OriginY, 8, 1e-2) {
		t.Fatalf("OriginX/OriginY did not move: (%v, %v)", hero.OriginX, hero.OriginY)
	}
	afterCorners := spriteWorldCorners(t, ed, "hero")
	for i := range 4 {
		dist := math.Hypot(float64(afterCorners[i].X-beforeCorners[i].X), float64(afterCorners[i].Y-beforeCorners[i].Y))
		if !(dist <= 1e-3) {
			t.Fatalf("corner %d moved by %g (> 1e-3): before=%+v after=%+v", i, dist, beforeCorners[i], afterCorners[i])
		}
	}
	if ed.History.Len() != 1 {
		t.Fatalf("History.Len() after pivot drag = %d, want 1", ed.History.Len())
	}

	// Verify Undo/Redo restores exact OriginX/OriginY/X/Y.
	afterYAML := saveYAML(t, ed)
	ed.Undo()
	if got := saveYAML(t, ed); !bytes.Equal(got, beforeYAML) {
		t.Fatal("Undo did not restore pre-pivot-drag YAML")
	}
	ed.Redo()
	if got := saveYAML(t, ed); !bytes.Equal(got, afterYAML) {
		t.Fatal("Redo did not restore post-pivot-drag YAML")
	}

	// Verify Alt-drag skips world position compensation (X/Y unchanged, OriginX/OriginY changes).
	prevX, prevY := hero.X, hero.Y
	bo = ed.ActiveScene().Object("hero")
	wOrigin = bo.World.TransformPoint(math2d.Vec2{})
	ox, oy = ed.WorldToCanvas(wOrigin.X, wOrigin.Y)
	if h := ed.BeginDrag2D(ox, oy); h != editor.Handle2DPivot {
		t.Fatalf("BeginDrag2D(alt) = %v, want Handle2DPivot", h)
	}
	ed.UpdateDrag2DWith(ox+10, oy+10, false, true)
	if !ed.EndDrag2D() {
		t.Fatal("EndDrag2D(alt) returned false")
	}
	if hero.X != prevX || hero.Y != prevY {
		t.Fatalf("Alt-drag pivot changed X/Y from (%v,%v) to (%v,%v)", prevX, prevY, hero.X, hero.Y)
	}

	// Smoke-draw pivot crosshair.
	var drawing core.Drawing
	ed.DrawViewport(&drawing, core.Size{Width: 640, Height: 360})

	// Verify SpaceScreen layer pivot drag keeps screen-space sprite corners stationary too.
	docScreen := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "ScreenPivot",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Camera:        &sceneformat.CameraDoc{X: 400, Y: 250, Zoom: sceneformat.Float32(1.5), Rotation: 0.2},
		Layers: []sceneformat.LayerDoc{{
			Name:  "hud",
			Space: sceneformat.SpaceScreen,
			Objects: []sceneformat.ObjectDoc{{
				ID:       "badge",
				X:        60,
				Y:        50,
				Rotation: 0.3,
				OriginX:  8,
				OriginY:  8,
				Sprite:   &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
			}},
		}},
	}
	screenEd, err := editor.New(docScreen, testResolver())
	if err != nil {
		t.Fatalf("editor.New(screen): %v", err)
	}
	screenEd.SetCanvasSize(640, 360)
	screenEd.SelectObject("badge")
	screenEd.SetPivotEditMode2D(true)
	screenBefore := spriteWorldCorners(t, screenEd, "badge")
	sx0, sy0 := screenEd.ScreenToCanvas(60, 50)
	if h := screenEd.BeginDrag2D(sx0, sy0); h != editor.Handle2DPivot {
		t.Fatalf("ScreenSpace BeginDrag2D = %v, want Handle2DPivot", h)
	}
	screenEd.UpdateDrag2D(sx0+12, sy0+8, false)
	if !screenEd.EndDrag2D() {
		t.Fatal("ScreenSpace EndDrag2D returned false")
	}
	screenAfter := spriteWorldCorners(t, screenEd, "badge")
	for i := range 4 {
		dist := math.Hypot(float64(screenAfter[i].X-screenBefore[i].X), float64(screenAfter[i].Y-screenBefore[i].Y))
		if !(dist <= 1e-3) {
			t.Fatalf("screen-space corner %d moved by %g (> 1e-3)", i, dist)
		}
	}
}

func TestPath2DAndPivot2DGuards(t *testing.T) {
	ed := newPath2DEditor(t,
		sceneformat.ObjectDoc{
			ID:      "hero",
			X:       80,
			Y:       60,
			OriginX: 8,
			OriginY: 8,
			Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
			Components: map[string]any{
				"path2d": map[string]any{
					"version": 1,
					"closed":  false,
					"points": []sceneformat.PathPoint2D{
						{X: 0, Y: 0, OutX: 20, OutY: 0},
						{X: 60, Y: 0, InX: -20, InY: 0},
						{X: 120, Y: 20, InX: -20, InY: 0},
					},
				},
			},
		},
		sceneformat.ObjectDoc{
			ID:     "other",
			X:      200,
			Y:      60,
			Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "slime"},
		},
	)
	ed.SelectObject("hero")
	ed.SetPivotEditMode2D(true)

	// 1. Multi-selection hides Handle2DPivot.
	ed.AddToSelection("other")
	if ed.Gizmo2DShown() {
		t.Fatal("Pivot gizmo should be hidden on multi-selection")
	}
	ed.SelectObject("hero")

	// 2. ViewMode3D disables PivotEditMode2D gizmo and Bezier handles.
	ed.SetViewMode(editor.ViewMode3D)
	if ed.Gizmo2DShown() {
		t.Fatal("Gizmo2DShown should be false in ViewMode3D")
	}
	if len(ed.ShapeHandles2D()) != 0 {
		t.Fatal("ShapeHandles2D should be empty in ViewMode3D")
	}
	if err := ed.ExecuteCommand(editor.CmdTogglePivotMode2D); err == nil {
		t.Fatal("CmdTogglePivotMode2D should be disabled in ViewMode3D")
	}
	ed.SetViewMode(editor.ViewMode2D)

	// 3. Locked / hidden object and locked layer block both pivot and path2d edits.
	ed.SetObjectLocked("hero", true)
	if ed.Gizmo2DShown() {
		t.Fatal("locked object should hide pivot gizmo")
	}
	if err := ed.InsertBezierPoint("hero", "path2d", "points", 0, 0.5); err == nil {
		t.Fatal("InsertBezierPoint should fail on locked object")
	}
	if err := ed.RemoveBezierPoint("hero", "path2d", "points", 1); err == nil {
		t.Fatal("RemoveBezierPoint should fail on locked object")
	}
	if err := ed.SetPath2DClosed("hero", "path2d", true); err == nil {
		t.Fatal("SetPath2DClosed should fail on locked object")
	}
	ed.SetObjectLocked("hero", false)

	ed.SetObjectHidden("hero", true)
	if ed.Gizmo2DShown() || len(ed.ShapeHandles2D()) != 0 {
		t.Fatal("hidden object should have no pivot or path handles")
	}
	ed.SetObjectHidden("hero", false)

	ed.SetLayerLocked("actors", true)
	if ed.Gizmo2DShown() {
		t.Fatal("locked layer should hide pivot gizmo")
	}
	if err := ed.InsertBezierPoint("hero", "path2d", "points", 0, 0.5); err == nil {
		t.Fatal("InsertBezierPoint should fail on locked layer")
	}
	ed.SetLayerLocked("actors", false)

	// 4. HistoryPreviewActive blocks both pivot drags and path2d edits.
	if err := ed.MoveObject("hero", 90, 60); err != nil {
		t.Fatalf("MoveObject: %v", err)
	}
	entries := ed.HistoryEntries()
	if len(entries) == 0 {
		t.Fatal("HistoryEntries is empty after MoveObject")
	}
	if err := ed.PreviewHistoryEntry(entries[0].ID); err != nil {
		t.Fatalf("PreviewHistoryEntry: %v", err)
	}
	if ed.Gizmo2DShown() {
		t.Fatal("Gizmo2DShown should be false during HistoryPreviewActive")
	}
	if err := ed.InsertBezierPoint("hero", "path2d", "points", 0, 0.5); err == nil {
		t.Fatal("InsertBezierPoint should fail during HistoryPreviewActive")
	}
	ed.ExitHistoryPreview()

	// 5. Non-finite coordinates rejected.
	nan := float32(math.NaN())
	if _, ok := ed.PickShapeHandle2D(nan, 0); ok {
		t.Fatal("PickShapeHandle2D accepted NaN")
	}
	if err := ed.InsertBezierPoint("hero", "path2d", "points", 0, math.NaN()); err == nil {
		t.Fatal("InsertBezierPoint accepted NaN parameter")
	}
	if err := ed.InsertBezierPoint("hero", "path2d", "points", 0, 1.0); err == nil {
		t.Fatal("InsertBezierPoint accepted out-of-range parameter 1.0")
	}
}

func TestCustomBezierComponentAndMountedViewportPath2DPivotFlow(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "camera_rail",
		Doc:  "Custom camera spline rail.",
		Fields: []sceneformat.Field{
			{Name: "closed", Kind: sceneformat.FieldBool, Default: false},
			{Name: "spline", Kind: sceneformat.FieldBezierPoints},
		},
	}); err != nil {
		t.Fatalf("Register camera_rail: %v", err)
	}
	ed := newPath2DEditor(t, sceneformat.ObjectDoc{
		ID:      "rail_obj",
		X:       100,
		Y:       80,
		OriginX: 8,
		OriginY: 8,
		Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
		Components: map[string]any{
			"camera_rail": map[string]any{
				"closed": false,
				"spline": []sceneformat.PathPoint2D{
					{X: 0, Y: 0, OutX: 25, OutY: -20},
					{X: 80, Y: 0, InX: -25, InY: -20, OutX: 25, OutY: 20},
					{X: 160, Y: 0, InX: -25, InY: 20},
				},
			},
		},
	})
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}
	ed.SelectObject("rail_obj")
	app := mountEditor(t, ed)
	ed.SetView2D(editor.View2D{X: 140, Y: 80, Zoom: 1})
	app.Settle()

	// Custom FieldBezierPoints component renders handles and supports right-click anchor removal.
	a1 := findHandle(t, ed.ShapeHandles2D(), "camera_rail", "spline", editor.ShapeHandleBezierAnchor, 1)
	app.Post(func() {
		if !ed.HandleCanvasSecondaryPress(a1.Pos.X, a1.Pos.Y) {
			t.Error("HandleCanvasSecondaryPress did not remove custom Bezier anchor")
		}
	})
	app.Settle()
	if pts := getPath2DPoints(t, ed, "rail_obj", "camera_rail", "spline"); len(pts) != 2 {
		t.Fatalf("custom spline points after secondary click = %d, want 2", len(pts))
	}
	undoInUI(app, ed)
	if pts := getPath2DPoints(t, ed, "rail_obj", "camera_rail", "spline"); len(pts) != 3 {
		t.Fatalf("custom spline points after Undo = %d, want 3", len(pts))
	}

	// Mounted drag of Handle2DPivot with SnapToGrid enabled keeps corners stationary and records 1 Undo step.
	ed.SetSnapToGrid(true)
	ed.SetGridSize(8)
	ed.SetPivotEditMode2D(true)
	app.Settle()
	beforeCorners := spriteWorldCorners(t, ed, "rail_obj")
	beforeYAML := saveYAML(t, ed)
	ox, oy := ed.WorldToCanvas(100, 80)
	app.DragAt("id:editor-viewport", pt(ox, oy), pt(15, 7))
	app.Settle()

	obj, _, _ := ed.FindObject("rail_obj")
	// Origin started at (8, 8); drag (+15, +7) snaps to (24, 16).
	if !near(obj.OriginX, 24, 1e-3) || !near(obj.OriginY, 16, 1e-3) {
		t.Fatalf("snapped Origin = (%v, %v), want (24, 16)", obj.OriginX, obj.OriginY)
	}
	afterCorners := spriteWorldCorners(t, ed, "rail_obj")
	for i := range 4 {
		dist := math.Hypot(float64(afterCorners[i].X-beforeCorners[i].X), float64(afterCorners[i].Y-beforeCorners[i].Y))
		if !(dist <= 1e-3) {
			t.Fatalf("mounted pivot drag corner %d moved by %g (> 1e-3)", i, dist)
		}
	}
	undoInUI(app, ed)
	if got := saveYAML(t, ed); !bytes.Equal(got, beforeYAML) {
		t.Fatal("Undo after mounted pivot drag did not restore original YAML")
	}
}

func TestPath2DRemoveBezierPointSelectedIndexAdjustment(t *testing.T) {
	ed := newPath2DEditor(t, sceneformat.ObjectDoc{
		ID: "curve",
		X:  50,
		Y:  50,
		Components: map[string]any{
			"path2d": map[string]any{
				"version": 1,
				"closed":  false,
				"points": []sceneformat.PathPoint2D{
					{X: 0, Y: 0},
					{X: 40, Y: 0},
					{X: 80, Y: 0},
					{X: 120, Y: 0},
					{X: 160, Y: 0},
				},
			},
		},
	})
	ed.SelectObject("curve")

	// Select knot 2 (X=80).
	if !ed.SelectBezierPoint2D("curve", "path2d", "points", 2) {
		t.Fatal("SelectBezierPoint2D(2) failed")
	}

	// 1. Delete knot BEFORE selected (index 0): selected index must decrement from 2 -> 1 (still X=80).
	if err := ed.RemoveBezierPoint("curve", "path2d", "points", 0); err != nil {
		t.Fatalf("RemoveBezierPoint(0): %v", err)
	}
	_, _, _, idx, ok := ed.SelectedBezierPoint2D()
	if !ok || idx != 1 {
		t.Fatalf("selected index after deleting before = (%d, %v), want (1, true)", idx, ok)
	}
	if pts := getPath2DPoints(t, ed, "curve", "path2d", "points"); pts[idx].X != 80 {
		t.Fatalf("selected knot X = %v, want 80", pts[idx].X)
	}

	// 2. Delete knot AFTER selected (index 3, X=160): selected index must stay 1 (still X=80).
	if err := ed.RemoveBezierPoint("curve", "path2d", "points", 3); err != nil {
		t.Fatalf("RemoveBezierPoint(3): %v", err)
	}
	_, _, _, idx, ok = ed.SelectedBezierPoint2D()
	if !ok || idx != 1 {
		t.Fatalf("selected index after deleting after = (%d, %v), want (1, true)", idx, ok)
	}

	// 3. Select last knot (index 2, X=120) and delete it: selected index must clamp to len(pts)-1 = 1.
	if !ed.SelectBezierPoint2D("curve", "path2d", "points", 2) {
		t.Fatal("SelectBezierPoint2D(2) failed")
	}
	if err := ed.RemoveBezierPoint("curve", "path2d", "points", 2); err != nil {
		t.Fatalf("RemoveBezierPoint(2): %v", err)
	}
	_, _, _, idx, ok = ed.SelectedBezierPoint2D()
	if !ok || idx != 1 {
		t.Fatalf("selected index after deleting last knot = (%d, %v), want (1, true)", idx, ok)
	}
}

func TestPath2DAndPivot2DStaleKnotAnd3DEscapeIsolation(t *testing.T) {
	ed := newPath2DEditor(t,
		sceneformat.ObjectDoc{
			ID:      "hero",
			X:       100,
			Y:       80,
			OriginX: 8,
			OriginY: 8,
			Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
			Components: map[string]any{
				"path2d": map[string]any{
					"version": 1,
					"closed":  false,
					"points": []sceneformat.PathPoint2D{
						{X: 30, Y: 0},
						{X: 70, Y: 0},
						{X: 110, Y: 0},
					},
				},
			},
		},
		sceneformat.ObjectDoc{
			ID:      "cube",
			X:       200,
			Y:       80,
			Mesh:    "box",
			OriginX: 8,
			OriginY: 8,
			Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "slime"},
		},
	)
	ed.SelectObject("hero")

	// Select knot 1, then verify PivotEditMode2D clears/hides it so CmdDelete deletes the object (not the knot).
	if !ed.SelectBezierPoint2D("hero", "path2d", "points", 1) {
		t.Fatal("SelectBezierPoint2D(1) failed")
	}
	ed.SetPivotEditMode2D(true)
	if _, _, _, _, ok := ed.SelectedBezierPoint2D(); ok {
		t.Fatal("SelectedBezierPoint2D must be false in PivotEditMode2D")
	}
	if err := ed.ExecuteCommand(editor.CmdDelete); err != nil {
		t.Fatalf("CmdDelete in PivotEditMode2D: %v", err)
	}
	if o, _, _ := ed.FindObject("hero"); o != nil {
		t.Fatal("CmdDelete in PivotEditMode2D should delete the selected object, not a hidden knot")
	}
	ed.Undo()
	ed.SetPivotEditMode2D(false)
	ed.SelectObject("hero")

	// Switching to ToolRotate clears knot selection so CmdDelete deletes the object.
	if !ed.SelectBezierPoint2D("hero", "path2d", "points", 1) {
		t.Fatal("SelectBezierPoint2D(1) failed")
	}
	ed.SetTool(editor.ToolRotate)
	if _, _, _, _, ok := ed.SelectedBezierPoint2D(); ok {
		t.Fatal("SelectedBezierPoint2D must be false in ToolRotate")
	}
	ed.SetTool(editor.ToolSelect)

	// Clicking object body outside Bezier handles clears knot selection.
	if !ed.SelectBezierPoint2D("hero", "path2d", "points", 1) {
		t.Fatal("SelectBezierPoint2D(1) failed")
	}
	hx, hy := ed.WorldToCanvas(100, 80)
	ed.HandleCanvasPress(hx, hy)
	if _, _, _, _, ok := ed.SelectedBezierPoint2D(); ok {
		t.Fatal("clicking object body outside Bezier handles should clear knot selection")
	}

	// Renaming the object keeps selectedBezierKnot bound to the new ID.
	if !ed.SelectBezierPoint2D("hero", "path2d", "points", 1) {
		t.Fatal("SelectBezierPoint2D(1) failed")
	}
	if err := ed.SetObjectID("hero", "hero_renamed"); err != nil {
		t.Fatalf("SetObjectID: %v", err)
	}
	gotID, _, _, gotIdx, ok := ed.SelectedBezierPoint2D()
	if !ok || gotID != "hero_renamed" || gotIdx != 1 {
		t.Fatalf("SelectedBezierPoint2D after rename = (%q, %d, %v), want (hero_renamed, 1, true)", gotID, gotIdx, ok)
	}

	// Escape in 3D view must NOT be swallowed by previously active 2D pivot mode or knot selection.
	app := mountEditor(t, ed)
	ed.SetPivotEditMode2D(true)
	ed.SetViewMode(editor.ViewMode3D)
	ed.SelectObject("cube")
	app.Settle()
	app.Key("escape")
	app.Settle()
	if ed.SelectionCount() != 0 {
		t.Fatalf("Escape in 3D view was swallowed; SelectionCount = %d, want 0", ed.SelectionCount())
	}
}

func TestPath2DAndPivot2DPrefabInstanceOverrides(t *testing.T) {
	const railPrefab = `version: 2
layers:
  - name: root
    objects:
      - id: rail
        x: 20
        "y": 10
        originX: 8
        originY: 8
        sprite:
          atlas: actors
          frame: hero
        components:
          path2d:
            version: 1
            closed: false
            points:
              - {x: 0, y: 0, inX: 0, inY: 0, outX: 25, outY: -20}
              - {x: 80, y: 0, inX: -25, inY: -20, outX: 25, outY: 20}
              - {x: 160, y: 0, inX: -25, inY: 20, outX: 0, outY: 0}
`
	resolver := sceneFiles{
		AtlasMap: testResolver(),
		files: map[string]string{
			"prefabs/rail.scene.yaml": railPrefab,
		},
	}
	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		Name:            "PrefabPath2D",
		VirtualWidth:    320,
		VirtualHeight:   180,
		BackgroundColor: "#141824",
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID:    "inst",
				X:     60,
				Y:     50,
				Scene: "prefabs/rail.scene.yaml",
			}},
		}},
	}
	ed, err := editor.New(doc, resolver)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetCanvasSize(640, 360)
	ed.SetView2D(editor.View2D{X: 160, Y: 90, Zoom: 1})

	const instRailID = "inst/rail"
	ed.SelectObject(instRailID)
	baseYAML := saveYAML(t, ed)

	// 1. Live anchor drag + commit + Undo/Redo on prefab instance.
	a1 := findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierAnchor, 1)
	if _, ok := ed.BeginShapeDrag2D(a1.Pos.X, a1.Pos.Y); !ok {
		t.Fatal("BeginShapeDrag2D failed on prefab instance path2d anchor")
	}
	ed.UpdateShapeDrag2D(a1.Pos.X+15, a1.Pos.Y-10)
	if !ed.EndShapeDrag2D() {
		t.Fatal("EndShapeDrag2D returned false on prefab instance")
	}
	pts := getPath2DPoints(t, ed, instRailID, "path2d", "points")
	if !near(float32(pts[1].X), 95, 1e-3) || !near(float32(pts[1].Y), -10, 1e-3) {
		t.Fatalf("prefab anchor 1 after drag = (%v,%v), want (95,-10)", pts[1].X, pts[1].Y)
	}
	draggedYAML := saveYAML(t, ed)
	ed.Undo()
	if got := saveYAML(t, ed); !bytes.Equal(got, baseYAML) {
		t.Fatal("Undo after prefab path2d drag did not restore base YAML")
	}
	ed.Redo()
	if got := saveYAML(t, ed); !bytes.Equal(got, draggedYAML) {
		t.Fatal("Redo after prefab path2d drag did not restore dragged YAML")
	}

	// 2. CancelShapeDrag2D on prefab instance restores exact pre-drag YAML with zero History step.
	histLen := ed.History.Len()
	a1 = findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierAnchor, 1)
	if _, ok := ed.BeginShapeDrag2D(a1.Pos.X, a1.Pos.Y); !ok {
		t.Fatal("BeginShapeDrag2D for cancel on prefab failed")
	}
	ed.UpdateShapeDrag2D(a1.Pos.X+40, a1.Pos.Y+30)
	if !ed.CancelShapeDrag2D() {
		t.Fatal("CancelShapeDrag2D on prefab returned false")
	}
	if ed.History.Len() != histLen || !bytes.Equal(saveYAML(t, ed), draggedYAML) {
		t.Fatal("CancelShapeDrag2D on prefab altered history or YAML")
	}

	// 3. InsertBezierPoint, CmdDelete on selected knot, and CmdTogglePath2DClosed on prefab instance.
	if err := ed.InsertBezierPoint(instRailID, "path2d", "points", 0, 0.5); err != nil {
		t.Fatalf("InsertBezierPoint on prefab: %v", err)
	}
	if pts := getPath2DPoints(t, ed, instRailID, "path2d", "points"); len(pts) != 4 {
		t.Fatalf("prefab len(points) after insert = %d, want 4", len(pts))
	}
	if err := ed.ExecuteCommand(editor.CmdDelete); err != nil {
		t.Fatalf("CmdDelete on selected Bezier knot of prefab instance: %v", err)
	}
	if pts := getPath2DPoints(t, ed, instRailID, "path2d", "points"); len(pts) != 3 {
		t.Fatalf("prefab len(points) after CmdDelete knot = %d, want 3", len(pts))
	}
	if err := ed.ExecuteCommand(editor.CmdTogglePath2DClosed); err != nil {
		t.Fatalf("CmdTogglePath2DClosed on prefab: %v", err)
	}
	if rawClosed, _ := ed.ComponentField(instRailID, "path2d", "closed"); rawClosed != true {
		t.Fatalf("prefab closed = %v, want true", rawClosed)
	}

	// 4. Handle2DPivot on prefab instance: zero-delta drag records NO override/history, real drag keeps corners stationary.
	ed.SetPivotEditMode2D(true)
	prePivotYAML := saveYAML(t, ed)
	histLen = ed.History.Len()
	bo := ed.ActiveScene().Object(instRailID)
	w0 := bo.World.TransformPoint(math2d.Vec2{})
	ox, oy := ed.WorldToCanvas(w0.X, w0.Y)

	if h := ed.BeginDrag2D(ox, oy); h != editor.Handle2DPivot {
		t.Fatalf("prefab BeginDrag2D = %v, want Handle2DPivot", h)
	}
	ed.UpdateDrag2D(ox, oy, false) // zero delta
	if ed.EndDrag2D() {
		t.Fatal("zero-delta Handle2DPivot drag on prefab should return false and record nothing")
	}
	if ed.History.Len() != histLen || !bytes.Equal(saveYAML(t, ed), prePivotYAML) {
		t.Fatal("zero-delta Handle2DPivot drag on prefab mutated history or YAML")
	}

	beforeCorners := spriteWorldCorners(t, ed, instRailID)
	if h := ed.BeginDrag2D(ox, oy); h != editor.Handle2DPivot {
		t.Fatalf("prefab BeginDrag2D(real) = %v, want Handle2DPivot", h)
	}
	ed.UpdateDrag2D(ox+12, oy-6, false)
	if !ed.EndDrag2D() {
		t.Fatal("prefab Handle2DPivot EndDrag2D returned false")
	}
	afterCorners := spriteWorldCorners(t, ed, instRailID)
	for i := range 4 {
		dist := math.Hypot(float64(afterCorners[i].X-beforeCorners[i].X), float64(afterCorners[i].Y-beforeCorners[i].Y))
		if !(dist <= 1e-3) {
			t.Fatalf("prefab pivot corner %d moved by %g (> 1e-3)", i, dist)
		}
	}
	afterPivotYAML := saveYAML(t, ed)
	ed.Undo()
	if !bytes.Equal(saveYAML(t, ed), prePivotYAML) {
		t.Fatal("Undo after prefab pivot drag did not restore prePivotYAML")
	}
	ed.Redo()
	if !bytes.Equal(saveYAML(t, ed), afterPivotYAML) {
		t.Fatal("Redo after prefab pivot drag did not restore afterPivotYAML")
	}
}

func TestPivot2DFlippedFrameEdgeCasesInsertDragAndAgentLock(t *testing.T) {
	// 1. Flipped atlas frame (Frame.FlipX=true, Frame.FlipY=true) keeps rendered sprite corners stationary.
	flippedAtlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "flipped.png"},
		Frames: map[string]sprite.Frame{
			"hero_flip": {
				Name: "hero_flip",
				W:    16, H: 16, Width: 16, Height: 16,
				FlipX: true, FlipY: true,
			},
		},
	}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "FlippedPivot",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID:       "flipped",
				X:        100,
				Y:        80,
				Rotation: 0.45,
				OriginX:  4,
				OriginY:  6,
				Sprite:   &sceneformat.SpriteRef{Atlas: "flipped", Frame: "hero_flip"},
			}},
		}},
	}
	edFlip, err := editor.New(doc, sceneformat.AtlasMap{"flipped": flippedAtlas})
	if err != nil {
		t.Fatalf("editor.New(flipped): %v", err)
	}
	edFlip.SetCanvasSize(640, 360)
	edFlip.SetView2D(editor.View2D{X: 100, Y: 80, Zoom: 1})
	edFlip.SelectObject("flipped")
	edFlip.SetPivotEditMode2D(true)

	renderedSpriteCorners := func() [4]math2d.Vec2 {
		sp := edFlip.ActiveScene().Object("flipped").Sprite
		tr := sp.Transform()
		w, h := sp.Frame.Width, sp.Frame.Height
		return [4]math2d.Vec2{
			tr.TransformPoint(math2d.Vec2{X: 0, Y: 0}),
			tr.TransformPoint(math2d.Vec2{X: w, Y: 0}),
			tr.TransformPoint(math2d.Vec2{X: w, Y: h}),
			tr.TransformPoint(math2d.Vec2{X: 0, Y: h}),
		}
	}
	beforeFlip := renderedSpriteCorners()
	ox, oy := edFlip.WorldToCanvas(100, 80)
	if h := edFlip.BeginDrag2D(ox, oy); h != editor.Handle2DPivot {
		t.Fatalf("flipped BeginDrag2D = %v, want Handle2DPivot", h)
	}
	edFlip.UpdateDrag2D(ox+14, oy-9, false)
	if !edFlip.EndDrag2D() {
		t.Fatal("flipped EndDrag2D returned false")
	}
	afterFlip := renderedSpriteCorners()
	for i := range 4 {
		dist := math.Hypot(float64(afterFlip[i].X-beforeFlip[i].X), float64(afterFlip[i].Y-beforeFlip[i].Y))
		if !(dist <= 1e-3) {
			t.Fatalf("flipped-frame corner %d moved by %g (> 1e-3): before=%+v after=%+v", i, dist, beforeFlip[i], afterFlip[i])
		}
	}

	// 2. Clicking Handle2DPivot when Origin is far outside sprite bounds must NOT deselect the object.
	ed := newPath2DEditor(t,
		sceneformat.ObjectDoc{
			ID:      "offpivot",
			X:       120,
			Y:       80,
			OriginX: -50,
			OriginY: -50,
			Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
			Components: map[string]any{
				"path2d": map[string]any{
					"version": 1,
					"closed":  false,
					"points": []sceneformat.PathPoint2D{
						{X: 0, Y: 0, OutX: 30, OutY: -20},
						{X: 100, Y: 0, InX: -30, InY: -20, OutX: 30, OutY: 20},
						{X: 200, Y: 0, InX: -30, InY: 20},
					},
				},
			},
		},
		sceneformat.ObjectDoc{
			ID:     "zero_scale",
			X:      40,
			Y:      40,
			ScaleX: sceneformat.Float32(0),
			ScaleY: sceneformat.Float32(1),
			Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
			Components: map[string]any{
				"path2d": map[string]any{
					"version": 1,
					"points": []sceneformat.PathPoint2D{
						{X: 0, Y: 0},
						{X: 60, Y: 0},
					},
				},
			},
		},
	)
	ed.SelectObject("offpivot")
	ed.SetPivotEditMode2D(true)
	px, py := ed.WorldToCanvas(120, 80)
	ed.HandleCanvasPress(px, py)
	if ed.SelectedID != "offpivot" {
		t.Fatalf("clicking Handle2DPivot outside sprite bounds deselected object: SelectedID = %q", ed.SelectedID)
	}

	// 3. Mid-drag Alt toggling (false -> true -> false) and CancelDrag2D on Handle2DPivot.
	preYAML := saveYAML(t, ed)
	preHist := ed.History.Len()
	if h := ed.BeginDrag2D(px, py); h != editor.Handle2DPivot {
		t.Fatalf("BeginDrag2D(offpivot) = %v", h)
	}
	ed.UpdateDrag2DWith(px+20, py+10, false, false) // compensated: X=140, Y=90
	obj, _, _ := ed.FindObject("offpivot")
	if !near(obj.X, 140, 1e-3) || !near(obj.Y, 90, 1e-3) {
		t.Fatalf("compensated mid-drag X/Y = (%v,%v), want (140,90)", obj.X, obj.Y)
	}
	ed.UpdateDrag2DWith(px+20, py+10, false, true) // Alt ON: X/Y return to (120,80)
	if !near(obj.X, 120, 1e-3) || !near(obj.Y, 80, 1e-3) {
		t.Fatalf("Alt-ON mid-drag X/Y = (%v,%v), want (120,80)", obj.X, obj.Y)
	}
	ed.UpdateDrag2DWith(px+20, py+10, false, false) // Alt OFF: X/Y compensated again
	if !near(obj.X, 140, 1e-3) || !near(obj.Y, 90, 1e-3) {
		t.Fatalf("Alt-OFF mid-drag X/Y = (%v,%v), want (140,90)", obj.X, obj.Y)
	}
	if !ed.CancelDrag2D() {
		t.Fatal("CancelDrag2D on Handle2DPivot returned false")
	}
	if ed.History.Len() != preHist || !bytes.Equal(saveYAML(t, ed), preYAML) {
		t.Fatal("CancelDrag2D on Handle2DPivot did not restore exact state with zero history")
	}

	// 4. Mid-drag Alt toggling on Bezier tangent handle + dragging ShapeHandleBezierInsert (cancel AND commit).
	ed.SetPivotEditMode2D(false)
	out1 := findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierOut, 1)
	if _, ok := ed.BeginShapeDrag2D(out1.Pos.X, out1.Pos.Y); !ok {
		t.Fatal("BeginShapeDrag2D(out1) failed")
	}
	ed.UpdateShapeDrag2DWith(out1.Pos.X+10, out1.Pos.Y-15, false) // mirrored: Out=(40,5) -> In=(-40,-5)
	pts := getPath2DPoints(t, ed, "offpivot", "path2d", "points")
	if !near(float32(pts[1].InX), -40, 1e-3) || !near(float32(pts[1].InY), -5, 1e-3) {
		t.Fatalf("mirrored mid-drag In = (%v,%v), want (-40,-5)", pts[1].InX, pts[1].InY)
	}
	ed.UpdateShapeDrag2DWith(out1.Pos.X+10, out1.Pos.Y-15, true) // Alt ON: In reverts to start (-30,-20)
	pts = getPath2DPoints(t, ed, "offpivot", "path2d", "points")
	if !near(float32(pts[1].InX), -30, 1e-3) || !near(float32(pts[1].InY), -20, 1e-3) {
		t.Fatalf("Alt-ON mid-drag In = (%v,%v), want (-30,-20)", pts[1].InX, pts[1].InY)
	}
	ed.CancelShapeDrag2D()

	// Drag ShapeHandleBezierInsert: cancel restores 3 points, commit records 4 points in 1 History step.
	ins0 := findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierInsert, 0)
	hIns, ok := ed.BeginShapeDrag2D(ins0.Pos.X, ins0.Pos.Y)
	if !ok || hIns.Kind != editor.ShapeHandleBezierAnchor || hIns.Index != 1 {
		t.Fatalf("BeginShapeDrag2D(BezierInsert) = (%+v, %v), want BezierAnchor 1", hIns, ok)
	}
	ed.UpdateShapeDrag2D(ins0.Pos.X+12, ins0.Pos.Y+18)
	ed.CancelShapeDrag2D()
	if len(getPath2DPoints(t, ed, "offpivot", "path2d", "points")) != 3 {
		t.Fatal("CancelShapeDrag2D on BezierInsert did not restore 3 points")
	}
	ins0 = findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierInsert, 0)
	if _, ok := ed.BeginShapeDrag2D(ins0.Pos.X, ins0.Pos.Y); !ok {
		t.Fatal("BeginShapeDrag2D(BezierInsert commit) failed")
	}
	ed.UpdateShapeDrag2D(ins0.Pos.X+12, ins0.Pos.Y+18)
	if !ed.EndShapeDrag2D() {
		t.Fatal("EndShapeDrag2D(BezierInsert) returned false")
	}
	if len(getPath2DPoints(t, ed, "offpivot", "path2d", "points")) != 4 {
		t.Fatal("EndShapeDrag2D on BezierInsert did not commit 4 points")
	}

	// 5. Zero-scale singular-matrix guard rejects both Handle2DPivot and FieldBezierPoints drags (no NaN/Inf).
	ed.SelectObject("zero_scale")
	ed.SetPivotEditMode2D(true)
	zx, zy := ed.WorldToCanvas(40, 40)
	if h := ed.BeginDrag2D(zx, zy); h != editor.Handle2DNone {
		t.Fatalf("BeginDrag2D on zero-scale object = %v, want Handle2DNone", h)
	}
	ed.SetPivotEditMode2D(false)
	if _, ok := ed.BeginShapeDrag2D(zx, zy); ok {
		t.Fatal("BeginShapeDrag2D on zero-scale object should return false")
	}

	// 6. Agent touch-lock blocks pivot drag and all Path2D mutations.
	ed.SelectObject("offpivot")
	ed.BeginAgentStep([]string{"offpivot"}, "agent editing path")
	if err := ed.InsertBezierPoint("offpivot", "path2d", "points", 0, 0.5); err == nil {
		t.Fatal("InsertBezierPoint should fail under agent touch lock")
	}
	if err := ed.RemoveBezierPoint("offpivot", "path2d", "points", 1); err == nil {
		t.Fatal("RemoveBezierPoint should fail under agent touch lock")
	}
	if err := ed.SetPath2DClosed("offpivot", "path2d", true); err == nil {
		t.Fatal("SetPath2DClosed should fail under agent touch lock")
	}
	a0 := findHandle(t, ed.ShapeHandles2D(), "path2d", "points", editor.ShapeHandleBezierAnchor, 0)
	if _, ok := ed.BeginShapeDrag2D(a0.Pos.X, a0.Pos.Y); ok {
		t.Fatal("BeginShapeDrag2D should fail under agent touch lock")
	}
	ed.SetPivotEditMode2D(true)
	if h := ed.BeginDrag2D(px, py); h != editor.Handle2DNone {
		t.Fatalf("BeginDrag2D(pivot) under agent touch lock = %v, want Handle2DNone", h)
	}
	ed.EndAgentStep()

	// 7. Custom FieldBezierPoints component with registered closed Default:true honors default when omitted in YAML.
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "loop_track",
		Doc:  "Closed-by-default Bezier loop.",
		Fields: []sceneformat.Field{
			{Name: "closed", Kind: sceneformat.FieldBool, Default: true},
			{Name: "curve", Kind: sceneformat.FieldBezierPoints},
		},
	}); err != nil {
		t.Fatalf("Register loop_track: %v", err)
	}
	edDef := newPath2DEditor(t, sceneformat.ObjectDoc{
		ID: "loop",
		X:  50,
		Y:  50,
		Components: map[string]any{
			"loop_track": map[string]any{
				"curve": []sceneformat.PathPoint2D{
					{X: 0, Y: 0},
					{X: 60, Y: 0},
					{X: 30, Y: 50},
				},
			},
		},
	})
	if err := edDef.SetComponentRegistry(reg); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}
	edDef.SelectObject("loop")
	// 3-point closed curve has 3 segments (73 tessellated points, including closing segment 2).
	shapes := edDef.VisibleShapes2D()
	if len(shapes) != 1 || len(shapes[0].Points) != 73 {
		t.Fatalf("default-closed loop_track tessellation = %d points, want 73", len(shapes[0].Points))
	}
	if err := edDef.InsertBezierPoint("loop", "loop_track", "curve", 2, 0.5); err != nil {
		t.Fatalf("InsertBezierPoint on default-closed closing segment 2: %v", err)
	}
}
